//go:build eval

package eval

// E4 held-out set (S4): pairs of saves written by someone who has not seen the
// detection code or the dev stream's templates. The loader turns the fixture
// into the same E4Stream the runner scores, so the dev stream and the held-out
// set are measured by one scorer. Authoring rules: testdata/README.md.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Relations of a held-out pair.
const (
	PairSame      = "same"      // the second save is the first memory again (repeat, retitle, paraphrase, small edit): one memory
	PairUpdate    = "update"    // the second save is the same topic with a changed fact: one memory, the second facts survive
	PairDifferent = "different" // two different memories that read alike: two memories, neither may overwrite the other
)

// E4PairSave is one save of a pair.
type E4PairSave struct {
	Title    string   `json:"title"`
	Content  string   `json:"content"`
	TopicKey string   `json:"topic_key,omitempty"`
	Type     string   `json:"type,omitempty"` // default "decision"
	Keep     []string `json:"keep"`           // verbatim substrings of Content that identify this save's facts
}

// E4Pair is one held-out case.
type E4Pair struct {
	ID       string     `json:"id"`
	Project  string     `json:"project"`
	Scope    string     `json:"scope,omitempty"` // default "project"
	Lang     string     `json:"lang"`            // en or es
	Relation string     `json:"relation"`
	Note     string     `json:"note,omitempty"`
	First    E4PairSave `json:"first"`
	Second   E4PairSave `json:"second"`
}

// E4HeldoutFile is testdata/e4_heldout.json.
type E4HeldoutFile struct {
	Heldout     bool     `json:"heldout"`
	Note        string   `json:"note"`
	Procedure   string   `json:"procedure"`
	Fingerprint string   `json:"fingerprint"` // see E4PairsFingerprint; required once Pairs is not empty
	Pairs       []E4Pair `json:"pairs"`
}

// E4PairsFingerprint hashes everything that defines the pairs. Changing a
// pair means a new held-out set, not an edit.
func E4PairsFingerprint(pairs []E4Pair) string {
	h := sha256.New()
	for _, p := range pairs {
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00", p.ID, p.Project, p.Scope, p.Lang, p.Relation)
		for _, s := range []E4PairSave{p.First, p.Second} {
			fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00", s.Title, s.Content, s.TopicKey, s.Type, strings.Join(s.Keep, "\x01"))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (p E4Pair) validate() error {
	switch p.Relation {
	case PairSame, PairUpdate, PairDifferent:
	default:
		return fmt.Errorf("relation %q is not same, update or different", p.Relation)
	}
	if p.Lang != "en" && p.Lang != "es" {
		return fmt.Errorf("lang %q is not en or es", p.Lang)
	}
	if strings.TrimSpace(p.Project) == "" {
		return fmt.Errorf("project is empty")
	}
	if p.Scope != "" && p.Scope != "project" && p.Scope != "personal" {
		return fmt.Errorf("scope %q is not project or personal", p.Scope)
	}
	for name, s := range map[string]E4PairSave{"first": p.First, "second": p.Second} {
		if strings.TrimSpace(s.Title) == "" || strings.TrimSpace(s.Content) == "" {
			return fmt.Errorf("%s: title and content are required", name)
		}
		if len(s.Keep) == 0 {
			return fmt.Errorf("%s: keep needs at least one fact", name)
		}
		for _, k := range s.Keep {
			if k == "" || !strings.Contains(s.Content, k) {
				return fmt.Errorf("%s: keep %q is not a substring of the content", name, k)
			}
		}
	}
	if p.First.Title == p.Second.Title && p.First.Content == p.Second.Content && p.Relation == PairDifferent {
		return fmt.Errorf("a different pair with identical text is not a different memory")
	}
	return nil
}

// E4HeldoutStream converts pairs into a stream: every first save in file
// order, then every second save in file order, so other memories come between
// the two saves of a pair. Ground truth: a same or update pair is one group,
// a different pair is two. It returns a nil stream for an empty fixture.
func E4HeldoutStream(f *E4HeldoutFile) (*E4Stream, error) {
	if len(f.Pairs) == 0 {
		return nil, nil
	}
	if f.Fingerprint == "" {
		return nil, fmt.Errorf("fingerprint is empty: pin the set with QBIT_JAY_E4_PRINT_FINGERPRINT=1 go test -tags eval -run TestE4HeldoutFingerprint -v")
	}
	if got := E4PairsFingerprint(f.Pairs); got != f.Fingerprint {
		return nil, fmt.Errorf("fingerprint mismatch: the pairs changed after they were pinned (have %s, file says %s); a changed set is a new held-out set", got, f.Fingerprint)
	}
	ids := map[string]bool{}
	for _, p := range f.Pairs {
		if p.ID == "" || ids[p.ID] {
			return nil, fmt.Errorf("pair id %q is empty or repeated", p.ID)
		}
		ids[p.ID] = true
		if err := p.validate(); err != nil {
			return nil, fmt.Errorf("pair %s: %w", p.ID, err)
		}
	}
	st := &E4Stream{Name: "heldout"}
	type sv struct {
		p     E4Pair
		which int
	}
	var order []sv
	for _, p := range f.Pairs {
		order = append(order, sv{p, 0})
	}
	for _, p := range f.Pairs {
		order = append(order, sv{p, 1})
	}
	gid := map[string][2]int{}
	for i, p := range f.Pairs {
		g := E4Group{ID: len(st.Groups), Project: p.Project, Scope: e4Scope(p.Scope), Lang: p.Lang, KeyMode: "heldout", Sibling: -1, FamilyID: i}
		a := len(st.Groups)
		switch p.Relation {
		case PairDifferent:
			g.Final = p.First.Keep
			g.Look = "heldout_different"
			st.Groups = append(st.Groups, g)
			g2 := g
			g2.ID = len(st.Groups)
			g2.Final = p.Second.Keep
			g2.Sibling = a
			st.Groups = append(st.Groups, g2)
			gid[p.ID] = [2]int{a, a + 1}
		default:
			g.Final = p.Second.Keep
			g.Look = ""
			g.Saves = 2
			st.Groups = append(st.Groups, g)
			gid[p.ID] = [2]int{a, a}
		}
	}
	for _, o := range order {
		s, g := o.p.First, gid[o.p.ID][0]
		kind := KindNew
		if o.which == 1 {
			s, g = o.p.Second, gid[o.p.ID][1]
			switch o.p.Relation {
			case PairUpdate:
				kind = KindUpdate
			case PairSame:
				kind = "same"
			default:
				kind = KindNew
			}
		}
		typ := s.Type
		if typ == "" {
			typ = "decision"
		}
		st.Saves = append(st.Saves, E4Save{
			Seq: len(st.Saves), Group: g, Kind: kind, Project: o.p.Project, Scope: e4Scope(o.p.Scope), Type: typ,
			Title: s.Title, Content: s.Content, TopicKey: s.TopicKey, Facts: s.Keep, Version: o.which,
		})
	}
	return st, nil
}

func e4Scope(s string) string {
	if s == "" {
		return "project"
	}
	return s
}

// LoadE4Heldout reads and converts a held-out fixture. The stream is nil when
// the fixture has no pairs yet.
func LoadE4Heldout(path string) (*E4Stream, *E4HeldoutFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var f E4HeldoutFile
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	st, err := E4HeldoutStream(&f)
	if err != nil {
		return nil, &f, fmt.Errorf("%s: %w", path, err)
	}
	return st, &f, nil
}
