//go:build eval

// Command m2measure measures how much a version-history encoding would save on
// a COPY of an engram database. It copies db, -wal and -shm into a fresh temp
// dir and opens only that copy. It prints sizes, counts and timings, never
// memory content.
//
//	go run -tags eval ./internal/qbit/eval/m2measure -db <path>/engram.db [-timing-sample 1500]
package main

import (
	"bytes"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/klauspost/compress/dict"
	"github.com/klauspost/compress/zstd"
	_ "modernc.org/sqlite"
)

type row struct {
	obs     int64
	version int
	odd     bool
	content []byte
}

func main() {
	src := flag.String("db", "", "path to the database copy (engram.db); -wal and -shm are copied alongside")
	sample := flag.Int("timing-sample", 1500, "rows sampled for timing each method")
	keyEvery := flag.Int("keyframe", 10, "keyframe interval for the bounded delta chain variant")
	flag.Parse()
	if *src == "" {
		fmt.Fprintln(os.Stderr, "need -db")
		os.Exit(2)
	}
	work, err := os.MkdirTemp("", "m2measure-")
	check(err)
	fmt.Println("working copy dir:", work)
	for _, suf := range []string{"", "-wal", "-shm"} {
		b, err := os.ReadFile(*src + suf)
		if err != nil {
			if suf == "" {
				check(err)
			}
			continue
		}
		check(os.WriteFile(filepath.Join(work, "engram.db"+suf), b, 0o600))
	}
	db, err := sql.Open("sqlite", filepath.Join(work, "engram.db"))
	check(err)
	defer db.Close()
	db.SetMaxOpenConns(1)

	// 1. size and page usage
	var pages, pageSize int64
	check(db.QueryRow(`PRAGMA page_count`).Scan(&pages))
	check(db.QueryRow(`PRAGMA page_size`).Scan(&pageSize))
	fmt.Printf("\n== 1. database (after applying WAL): %.2f MB, %d pages x %d\n", mb(pages*pageSize), pages, pageSize)
	rs, err := db.Query(`SELECT name, SUM(pgsize), COUNT(*) FROM dbstat GROUP BY name ORDER BY 2 DESC LIMIT 8`)
	if err != nil {
		fmt.Println("dbstat unavailable:", err)
	} else {
		for rs.Next() {
			var n string
			var sz, c int64
			check(rs.Scan(&n, &sz, &c))
			fmt.Printf("  dbstat %-40s %9.2f MB (%d pages) %5.1f%%\n", n, mb(sz), c, 100*float64(sz)/float64(pages*pageSize))
		}
		rs.Close()
	}

	rs, err = db.Query(`SELECT v.observation_id, v.version, ifnull(o.topic_key,'') GLOB 'odd/*/tasks', v.content
		FROM observation_versions v LEFT JOIN observations o ON o.id = v.observation_id
		ORDER BY v.observation_id, v.version`)
	check(err)
	var rows []row
	chains := map[int64][]int{}
	var rawTotal, rawOdd, oddRows int64
	for rs.Next() {
		var r row
		var odd int
		var c string
		check(rs.Scan(&r.obs, &r.version, &odd, &c))
		r.odd = odd == 1
		r.content = []byte(c)
		rawTotal += int64(len(c))
		if r.odd {
			rawOdd += int64(len(c))
			oddRows++
		}
		chains[r.obs] = append(chains[r.obs], len(rows))
		rows = append(rows, r)
	}
	check(rs.Err())
	rs.Close()
	longest := 0
	for _, ix := range chains {
		if len(ix) > longest {
			longest = len(ix)
		}
	}
	fmt.Printf("  observation_versions: %d rows, %d observations, longest chain %d, content bytes %.2f MB = %.1f%% of db file; ODD mirror (odd/*/tasks): %d rows, %.2f MB = %.1f%% of history bytes\n",
		len(rows), len(chains), longest, mb(rawTotal), 100*float64(rawTotal)/float64(pages*pageSize), oddRows, mb(rawOdd), 100*float64(rawOdd)/float64(rawTotal))
	var live, liveOdd int64
	_ = db.QueryRow(`SELECT ifnull(SUM(length(content)),0), ifnull(SUM(CASE WHEN topic_key GLOB 'odd/*/tasks' THEN length(content) END),0) FROM observations`).Scan(&live, &liveOdd)
	fmt.Printf("  observations content bytes (live): %.2f MB, ODD %.2f MB\n", mb(live), mb(liveOdd))
	if len(rows) == 0 {
		return
	}

	fmt.Printf("\n== 2/3. methods, raw history = %.2f MB (content only; timings in microseconds per row)\n", mb(rawTotal))
	fmt.Printf("%-34s %10s %8s | %9s %9s | %9s %9s\n", "method", "bytes MB", "reduce%", "enc p50", "enc p95", "dec p50", "dec p95")

	stride := len(rows) / *sample
	if stride < 1 {
		stride = 1
	}
	var sampleIdx []int
	sampled := map[int]bool{}
	for i := 0; i < len(rows); i += stride {
		sampleIdx = append(sampleIdx, i)
		sampled[i] = true
	}

	// (a) per-row levels
	levels := []struct {
		name string
		l    zstd.EncoderLevel
	}{{"zstd L1 fastest", zstd.SpeedFastest}, {"zstd L3 default", zstd.SpeedDefault}, {"zstd L7 better", zstd.SpeedBetterCompression}, {"zstd L11 best", zstd.SpeedBestCompression}}
	for _, lv := range levels {
		enc, _ := zstd.NewWriter(nil, zstd.WithEncoderLevel(lv.l), zstd.WithEncoderConcurrency(1))
		dec, _ := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1))
		var total int64
		for _, r := range rows {
			total += int64(len(enc.EncodeAll(r.content, nil)))
		}
		var et, dt []time.Duration
		for _, i := range sampleIdx {
			c := enc.EncodeAll(rows[i].content, nil)
			et = append(et, rep(func() { enc.EncodeAll(rows[i].content, nil) }))
			var out []byte
			var err error
			dt = append(dt, rep(func() { out, err = dec.DecodeAll(c, nil) }))
			check(err)
			if !bytes.Equal(out, rows[i].content) {
				panic("mismatch")
			}
		}
		report(lv.name, total, rawTotal, et, dt)
		enc.Close()
		dec.Close()
	}

	// (b) trained dictionary: train on every 5th row (<=2000 samples), evaluate
	// on held-out rows and on all rows.
	var train [][]byte
	held := make([]bool, len(rows))
	for i := range rows {
		if i%5 == 0 && len(train) < 2000 {
			train = append(train, rows[i].content)
			held[i] = true
		}
	}
	for _, size := range []int{32 << 10, 112 << 10} {
		t0 := time.Now()
		dd, err := dict.BuildZstdDict(train, dict.Options{MaxDictSize: size, HashBytes: 6, ZstdDictID: 7, ZstdLevel: zstd.SpeedDefault})
		if err != nil {
			fmt.Printf("dict %d KB: build error: %v\n", size>>10, err)
			continue
		}
		buildT := time.Since(t0)
		enc, _ := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderConcurrency(1), zstd.WithEncoderDict(dd))
		dec, _ := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderDicts(dd))
		var total, heldRaw, heldComp int64
		for i, r := range rows {
			n := int64(len(enc.EncodeAll(r.content, nil)))
			total += n
			if !held[i] {
				heldRaw += int64(len(r.content))
				heldComp += n
			}
		}
		var et, dt []time.Duration
		for _, i := range sampleIdx {
			c := enc.EncodeAll(rows[i].content, nil)
			et = append(et, rep(func() { enc.EncodeAll(rows[i].content, nil) }))
			var out []byte
			var err error
			dt = append(dt, rep(func() { out, err = dec.DecodeAll(c, nil) }))
			check(err)
			if !bytes.Equal(out, rows[i].content) {
				panic("mismatch")
			}
		}
		report(fmt.Sprintf("zstd L3 + dict %dKB (all rows)", size>>10), total, rawTotal, et, dt)
		fmt.Printf("    held-out rows only: %.1f%% reduction; dict build %.1fs, dict bytes %d (must be stored once)\n", 100*(1-float64(heldComp)/float64(heldRaw)), buildT.Seconds(), len(dd))
	}

	// (c) delta against the next newer version: zstd with the newer version's
	// content as a raw dictionary; the newest version of each chain is a plain
	// zstd frame. The keyframe variant also stores every k-th version (counted
	// from the newest) as a plain frame to bound the chain.
	for _, lv := range []struct {
		name string
		l    zstd.EncoderLevel
		key  int
	}{{"delta L3 (full chain)", zstd.SpeedDefault, 0}, {fmt.Sprintf("delta L3 keyframe/%d", *keyEvery), zstd.SpeedDefault, *keyEvery}, {"delta L11 (full chain)", zstd.SpeedBestCompression, 0}} {
		deltaRun(lv.name, lv.l, lv.key, rows, chains, sampleIdx, sampled, rawTotal)
	}
	fmt.Println("\nworking copy kept at:", work, "(delete when done)")
}

func deltaRun(name string, level zstd.EncoderLevel, key int, rows []row, chains map[int64][]int, sampleIdx []int, sampled map[int]bool, rawTotal int64) {
	plain, _ := zstd.NewWriter(nil, zstd.WithEncoderLevel(level), zstd.WithEncoderConcurrency(1))
	dplain, _ := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1))
	defer plain.Close()
	defer dplain.Close()
	stored := make([][]byte, len(rows))
	isFull := make([]bool, len(rows))
	var total int64
	var et, dt []time.Duration
	for _, ix := range chains {
		n := len(ix)
		for pos := n - 1; pos >= 0; pos-- {
			i := ix[pos]
			if pos == n-1 || (key > 0 && (n-1-pos)%key == 0) {
				stored[i] = plain.EncodeAll(rows[i].content, nil)
				isFull[i] = true
			} else {
				ref := rows[ix[pos+1]].content
				e, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(level), zstd.WithEncoderConcurrency(1), zstd.WithEncoderDictRaw(1, ref), zstd.WithWindowSize(1<<20))
				check(err)
				stored[i] = e.EncodeAll(rows[i].content, nil)
				e.Close()
			}
			if sampled[i] {
				full, ref := isFull[i], []byte(nil)
				if !full {
					ref = rows[ix[pos+1]].content
				}
				et = append(et, rep(func() {
					if full {
						plain.EncodeAll(rows[i].content, nil)
						return
					}
					e, _ := zstd.NewWriter(nil, zstd.WithEncoderLevel(level), zstd.WithEncoderConcurrency(1), zstd.WithEncoderDictRaw(1, ref), zstd.WithWindowSize(1<<20))
					e.EncodeAll(rows[i].content, nil)
					e.Close()
				}))
			}
			total += int64(len(stored[i]))
		}
	}
	decodeOne := func(i int, ref []byte) []byte {
		if isFull[i] {
			out, err := dplain.DecodeAll(stored[i], nil)
			check(err)
			return out
		}
		d, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderDictRaw(1, ref))
		check(err)
		out, err := d.DecodeAll(stored[i], nil)
		check(err)
		d.Close()
		return out
	}
	// single-step decode cost with the reference already in hand
	for _, i := range sampleIdx {
		var ref []byte
		if !isFull[i] {
			ix := chains[rows[i].obs]
			for p, j := range ix {
				if j == i {
					ref = rows[ix[p+1]].content
				}
			}
		}
		out := decodeOne(i, ref)
		dt = append(dt, rep(func() { decodeOne(i, ref) }))
		if !bytes.Equal(out, rows[i].content) {
			panic("mismatch")
		}
	}
	report(name, total, rawTotal, et, dt)

	// worst case: oldest version of the longest chain, decoded through the chain
	var worst []int
	for _, ix := range chains {
		if len(ix) > len(worst) {
			worst = ix
		}
	}
	var chainT []time.Duration
	hops := 0
	for rep := 0; rep < 5; rep++ {
		t := time.Now()
		p := 0
		for !isFull[worst[p]] {
			p++
		}
		hops = p + 1
		cur := decodeOne(worst[p], nil)
		for q := p - 1; q >= 0; q-- {
			cur = decodeOne(worst[q], cur)
		}
		chainT = append(chainT, time.Since(t))
		if !bytes.Equal(cur, rows[worst[0]].content) {
			panic("chain mismatch")
		}
	}
	sort.Slice(chainT, func(a, b int) bool { return chainT[a] < chainT[b] })
	fmt.Printf("    worst case: oldest of longest chain (%d versions): %d decodes, %.1f ms (median of 5)\n", len(worst), hops, float64(chainT[2].Microseconds())/1000)
	var depthSum int64
	var depthMax int
	for _, ix := range chains {
		for p := range ix {
			d := 0
			for q := p; !isFull[ix[q]]; q++ {
				d++
			}
			depthSum += int64(d + 1)
			if d+1 > depthMax {
				depthMax = d + 1
			}
		}
	}
	fmt.Printf("    decodes needed to read a random version: mean %.1f, max %d\n", float64(depthSum)/float64(len(rows)), depthMax)
}

func report(name string, total, raw int64, et, dt []time.Duration) {
	fmt.Printf("%-34s %10.2f %7.1f%% | %9.0f %9.0f | %9.0f %9.0f\n", name, mb(total), 100*(1-float64(total)/float64(raw)),
		pct(et, 50), pct(et, 95), pct(dt, 50), pct(dt, 95))
}

func pct(d []time.Duration, p int) float64 {
	if len(d) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	i := (len(s)*p + 99) / 100
	if i >= len(s) {
		i = len(s) - 1
	}
	return float64(s[i].Nanoseconds()) / 1000
}

// rep times f as the mean of several runs: the Windows clock is too coarse for
// a single sub-millisecond call.
func rep(f func()) time.Duration {
	const n = 20
	t := time.Now()
	for k := 0; k < n; k++ {
		f()
	}
	return time.Since(t) / n
}

func mb(n int64) float64 { return float64(n) / (1 << 20) }

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
