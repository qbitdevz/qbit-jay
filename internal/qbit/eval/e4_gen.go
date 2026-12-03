//go:build eval

package eval

// E4 (saving) generator: a deterministic synthetic save stream with its ground
// truth. The files e4*.go import nothing from the rest of the eval package, so
// scripts/qbit/e4-baseline.sh can copy them alone into an upstream Engram
// clone. Nothing here touches the product.
//
// The ground truth is the Group of every save: saves with the same Group are
// the same underlying memory and should end up as one stored memory; saves
// with different Groups are different memories and must never share a row,
// however alike they read.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"strings"
)

// DefaultE4Seed is the seed of the reported dev stream.
const DefaultE4Seed uint64 = 20261202

// DefaultE4Families is the number of families (a family is a project, a scope
// and a component that hold two or three lookalike memories).
const DefaultE4Families = 60

// Save kinds. KindNew is the first save of a memory; the rest are repeats of
// it. Every repeat belongs to the same Group as its first save.
const (
	KindNew        = "new"
	KindExact      = "exact"      // identical title, content and type
	KindRetitle    = "retitle"    // same content, another title
	KindParaphrase = "paraphrase" // other title and other wording, same facts
	KindEdit       = "edit"       // same text with a small edit
	KindUpdate     = "update"     // the same topic with a changed fact
	KindTranslate  = "translate"  // the same memory saved again in the other language
)

// Look labels the relation of a new memory to the others (empty for an
// ordinary memory). All of them are different memories.
const (
	LookAspect      = "lookalike_aspect"  // same component, another aspect or symptom
	LookSubject     = "lookalike_subject" // same component and aspect, another subject
	LookCause       = "lookalike_cause"   // same component and symptom, another cause
	LookCollide     = "lookalike_collide" // a lookalike that also reuses its sibling's topic_key
	LookTwinScope   = "twin_scope"        // identical text, other scope
	LookTwinProject = "twin_project"      // identical text, other project
)

// Topic key behaviours of the agent that sends a memory's saves.
const (
	KeyAll       = "key_all"        // the same topic_key on every save
	KeyNone      = "key_none"       // never a topic_key
	KeyLate      = "key_late"       // the first save has none, the repeats have one
	KeyFirstOnly = "key_first_only" // only the first save has one
	KeyDrift     = "key_drift"      // a different topic_key on every save
)

// E4Save is one mem_save call of the stream.
type E4Save struct {
	Seq      int      `json:"seq"`
	Group    int      `json:"group"` // ground truth: same Group = same memory
	Kind     string   `json:"kind"`
	Project  string   `json:"project"`
	Scope    string   `json:"scope"`
	Type     string   `json:"type"`
	Title    string   `json:"title"`
	Content  string   `json:"content"`
	TopicKey string   `json:"topic_key,omitempty"`
	Facts    []string `json:"facts"`   // verbatim substrings of Content that identify this version
	Version  int      `json:"version"` // 0 first; +1 per update
}

// E4Group describes one underlying memory.
type E4Group struct {
	ID       int      `json:"id"`
	Project  string   `json:"project"`
	Scope    string   `json:"scope"`
	Lang     string   `json:"lang"`
	Look     string   `json:"look,omitempty"`
	KeyMode  string   `json:"key_mode"`
	Final    []string `json:"final_facts"` // facts of the latest version
	Saves    int      `json:"saves"`
	Comp     string   `json:"comp"`
	Sibling  int      `json:"sibling"` // group id of the lookalike this one was built against, or -1
	FamilyID int      `json:"family"`
}

// E4Stream is a save stream with its ground truth.
type E4Stream struct {
	Name   string    `json:"name"`
	Seed   uint64    `json:"seed"`
	Saves  []E4Save  `json:"saves"`
	Groups []E4Group `json:"groups"`
}

// Possible is the number of duplicates a perfect saver would remove.
func (s *E4Stream) Possible() int { return len(s.Saves) - len(s.Groups) }

// Fingerprint hashes the whole stream.
func (s *E4Stream) Fingerprint() string {
	h := sha256.New()
	for _, v := range s.Saves {
		fmt.Fprintf(h, "%d\x00%d\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00", v.Seq, v.Group, v.Kind, v.Project, v.Scope, v.Type, v.Title, v.Content, v.TopicKey)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// lex is a term in English and Spanish; the first form is the canonical one,
// the others are synonyms a paraphrase may use.
type lex struct{ en, es []string }

func (l lex) get(lang string, i int) string {
	f := l.en
	if lang == "es" {
		f = l.es
	}
	return f[i%len(f)]
}

type e4Comp struct {
	name lex
	slug string
}

var e4Comps = []e4Comp{
	{lex{[]string{"auth service", "authentication service"}, []string{"servicio de autenticación", "servicio de auth"}}, "auth"},
	{lex{[]string{"billing API", "invoicing API"}, []string{"API de facturación", "API de cobros"}}, "billing"},
	{lex{[]string{"search index", "search service"}, []string{"índice de búsqueda", "servicio de búsqueda"}}, "search"},
	{lex{[]string{"notification worker", "notifications job"}, []string{"worker de notificaciones", "job de notificaciones"}}, "notify"},
	{lex{[]string{"report exporter", "export job"}, []string{"exportador de reportes", "job de exportación"}}, "export"},
	{lex{[]string{"upload pipeline", "file ingest"}, []string{"pipeline de subida", "ingesta de archivos"}}, "upload"},
	{lex{[]string{"feature-flag service", "flags service"}, []string{"servicio de feature flags", "servicio de flags"}}, "flags"},
	{lex{[]string{"mobile sync", "sync engine"}, []string{"sincronización móvil", "motor de sync"}}, "sync"},
	{lex{[]string{"admin dashboard", "back-office"}, []string{"panel de administración", "back-office"}}, "admin"},
	{lex{[]string{"payment gateway client", "payments client"}, []string{"cliente de la pasarela de pagos", "cliente de pagos"}}, "payments"},
}

type e4Aspect struct {
	name   lex
	unitEN string
	unitES string
	lo, hi int
	slug   string
}

var e4Aspects = []e4Aspect{
	{lex{[]string{"token expiry", "token lifetime"}, []string{"expiración del token", "vida del token"}}, "minutes", "minutos", 5, 120, "token-expiry"},
	{lex{[]string{"retry limit", "retry policy"}, []string{"límite de reintentos", "política de reintentos"}}, "attempts", "intentos", 2, 9, "retry-limit"},
	{lex{[]string{"cache TTL", "cache lifetime"}, []string{"TTL de caché", "vigencia de la caché"}}, "seconds", "segundos", 30, 900, "cache-ttl"},
	{lex{[]string{"pagination limit", "page size"}, []string{"límite de paginación", "tamaño de página"}}, "items", "elementos", 20, 500, "page-size"},
	{lex{[]string{"log retention", "log retention window"}, []string{"retención de logs", "ventana de retención de logs"}}, "days", "días", 7, 90, "log-retention"},
	{lex{[]string{"rate limit", "request quota"}, []string{"límite de tasa", "cuota de solicitudes"}}, "requests per minute", "solicitudes por minuto", 60, 1200, "rate-limit"},
	{lex{[]string{"batch size", "chunk size"}, []string{"tamaño de lote", "tamaño de bloque"}}, "rows", "filas", 100, 5000, "batch-size"},
	{lex{[]string{"request timeout", "response deadline"}, []string{"tiempo de espera", "plazo de respuesta"}}, "ms", "ms", 200, 8000, "timeout"},
	{lex{[]string{"worker concurrency", "parallelism"}, []string{"concurrencia de workers", "paralelismo"}}, "workers", "workers", 2, 32, "concurrency"},
	{lex{[]string{"backup interval", "backup schedule"}, []string{"intervalo de respaldo", "frecuencia de respaldo"}}, "hours", "horas", 1, 24, "backup-interval"},
}

var e4Subjects = []lex{
	{[]string{"mobile clients"}, []string{"clientes móviles"}},
	{[]string{"admin users"}, []string{"usuarios admin"}},
	{[]string{"the public API"}, []string{"la API pública"}},
	{[]string{"internal jobs"}, []string{"jobs internos"}},
	{[]string{"EU tenants"}, []string{"tenants de la UE"}},
	{[]string{"free-tier accounts"}, []string{"cuentas gratuitas"}},
	{[]string{"batch imports"}, []string{"importaciones masivas"}},
	{[]string{"the staging environment"}, []string{"el entorno de staging"}},
}

var e4Reasons = []lex{
	{[]string{"to cut p95 latency"}, []string{"para bajar la latencia p95"}},
	{[]string{"to avoid hammering the database"}, []string{"para no saturar la base de datos"}},
	{[]string{"because the provider throttles beyond that"}, []string{"porque el proveedor limita por encima de eso"}},
	{[]string{"to keep memory under the 512 MB limit"}, []string{"para mantener la memoria bajo el límite de 512 MB"}},
	{[]string{"after the incident of last week"}, []string{"después del incidente de la semana pasada"}},
	{[]string{"to match the contract with the client"}, []string{"para cumplir el contrato con el cliente"}},
	{[]string{"to reduce support tickets"}, []string{"para reducir los tickets de soporte"}},
	{[]string{"so retries do not pile up"}, []string{"para que los reintentos no se acumulen"}},
}

type e4BugCause struct{ cause, fix lex }

type e4Symptom struct {
	name   lex
	slug   string
	causes []e4BugCause
}

var e4Symptoms = []e4Symptom{
	{lex{[]string{"duplicate emails are sent"}, []string{"se envían correos duplicados"}}, "duplicate-emails", []e4BugCause{
		{lex{[]string{"two workers race on the same row"}, []string{"dos workers compiten por la misma fila"}}, lex{[]string{"added a row lock around the send"}, []string{"se agregó un bloqueo de fila alrededor del envío"}}},
		{lex{[]string{"the retry fires before the ack arrives"}, []string{"el reintento se dispara antes de que llegue el ack"}}, lex{[]string{"wait for the ack before retrying"}, []string{"esperar el ack antes de reintentar"}}},
	}},
	{lex{[]string{"results look stale after a deploy"}, []string{"los resultados se ven viejos tras un deploy"}}, "stale-results", []e4BugCause{
		{lex{[]string{"the cache is not invalidated on write"}, []string{"la caché no se invalida al escribir"}}, lex{[]string{"invalidate the key in the write path"}, []string{"invalidar la clave en la ruta de escritura"}}},
		{lex{[]string{"the old pods keep serving from memory"}, []string{"los pods viejos siguen sirviendo desde memoria"}}, lex{[]string{"restart the pods on every release"}, []string{"reiniciar los pods en cada release"}}},
	}},
	{lex{[]string{"memory grows on large uploads"}, []string{"la memoria crece con subidas grandes"}}, "memory-growth", []e4BugCause{
		{lex{[]string{"the buffer is never bounded"}, []string{"el buffer nunca tiene límite"}}, lex{[]string{"cap the buffer at 8 MB"}, []string{"limitar el buffer a 8 MB"}}},
		{lex{[]string{"the temp files are not removed"}, []string{"los archivos temporales no se borran"}}, lex{[]string{"remove the temp file in a defer"}, []string{"borrar el archivo temporal en un defer"}}},
	}},
	{lex{[]string{"requests time out under load"}, []string{"las solicitudes expiran bajo carga"}}, "timeouts", []e4BugCause{
		{lex{[]string{"a missing index forces a full scan"}, []string{"un índice faltante fuerza un escaneo completo"}}, lex{[]string{"added an index on tenant and date"}, []string{"se agregó un índice por tenant y fecha"}}},
		{lex{[]string{"the connection pool is too small"}, []string{"el pool de conexiones es muy pequeño"}}, lex{[]string{"raise the pool to 40 connections"}, []string{"subir el pool a 40 conexiones"}}},
	}},
	{lex{[]string{"invoice totals are off by a cent"}, []string{"los totales de factura difieren por un centavo"}}, "invoice-totals", []e4BugCause{
		{lex{[]string{"floats are rounded before summing"}, []string{"los flotantes se redondean antes de sumar"}}, lex{[]string{"sum in integer cents"}, []string{"sumar en centavos enteros"}}},
		{lex{[]string{"the tax is applied twice on credit notes"}, []string{"el impuesto se aplica dos veces en notas de crédito"}}, lex{[]string{"skip the tax step for credit notes"}, []string{"omitir el paso de impuesto en notas de crédito"}}},
	}},
	{lex{[]string{"users get logged out at random"}, []string{"los usuarios salen de sesión al azar"}}, "random-logout", []e4BugCause{
		{lex{[]string{"the session cookie is rewritten on refresh"}, []string{"la cookie de sesión se reescribe al refrescar"}}, lex{[]string{"keep the cookie on refresh"}, []string{"conservar la cookie al refrescar"}}},
		{lex{[]string{"the clock skew breaks the signature check"}, []string{"el desfase de reloj rompe la verificación de firma"}}, lex{[]string{"allow 30 seconds of skew"}, []string{"permitir 30 segundos de desfase"}}},
	}},
}

// e4Project is a project of the stream and the language its agents write in.
type e4Project struct {
	name string
	lang string
}

var e4Projects = []e4Project{
	{"billing-api", "en"}, {"mobile-app", "en"}, {"portal-clientes", "es"}, {"data-pipeline", "en"}, {"infra-ops", "es"},
}

// memSpec is a memory before it is rendered into text.
type memSpec struct {
	bug     bool
	comp    int
	aspect  int // decision
	subject int // decision, -1 for none
	reason  int // decision
	symptom int // bug
	cause   int // bug
	value   int // decision
	value2  int // decision, after an update
	reason2 int // decision, after an update
	release string
	slugKey string
}

func (m memSpec) typ() string {
	if m.bug {
		return "bugfix"
	}
	return "decision"
}

func e4Value(a e4Aspect, lang string, v int) string {
	u := a.unitEN
	if lang == "es" {
		u = a.unitES
	}
	return fmt.Sprintf("%d %s", v, u)
}

// e4Variant says how a save words the memory: the synonyms, title and body
// styles, and for an update which version of the facts.
type e4Variant struct {
	title, body, compSyn, nameSyn int
	version                       int
}

func cap1(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

// render writes a memory in a language and variant; it returns title, content
// and the facts (verbatim substrings of the content).
func render(m memSpec, lang string, v e4Variant) (title, content string, facts []string) {
	comp := e4Comps[m.comp]
	compName := comp.name.get(lang, v.compSyn)
	r := strings.NewReplacer("{comp}", compName, "{Comp}", cap1(compName), "{slug}", comp.slug)
	es := lang == "es"
	if !m.bug {
		a := e4Aspects[m.aspect]
		val := e4Value(a, lang, m.value)
		why := e4Reasons[m.reason].get(lang, 0)
		if v.version > 0 {
			val = e4Value(a, lang, m.value2)
			why = e4Reasons[m.reason2].get(lang, 0)
		}
		what := a.name.get(lang, v.nameSyn)
		if m.subject >= 0 {
			sub := e4Subjects[m.subject].get(lang, 0)
			if es {
				what += " para " + sub
			} else {
				what += " for " + sub
			}
		}
		r = strings.NewReplacer("{comp}", compName, "{Comp}", cap1(compName), "{slug}", comp.slug,
			"{what}", what, "{What}", cap1(what), "{val}", val, "{why}", why, "{why}", cap1(why))
		facts = []string{val, why}
		var titles, bodies []string
		if es {
			titles = []string{"{Comp}: {what} = {val}", "Fijar {what} en {comp} a {val}", "{What} acordado para {comp}: {val}", "Se define {what} ({val}) en {comp}"}
			bodies = []string{
				"**What**: Se fijó {what} en {comp} a {val}.\n**Why**: {why}.\n**Where**: internal/{slug}/config.go\n**Learned**: mantener esto alineado con el contrato del cliente.",
				"Decidimos que {what} en {comp} es {val}, {why}. Aplica a internal/{slug}.",
				"- {Comp}: {what} -> {val}\n- Motivo: {why}\n- Código: internal/{slug}",
				"{val} es ahora {what} de {comp} ({why}).",
			}
		} else {
			titles = []string{"{Comp}: {what} = {val}", "Set {what} in the {comp} to {val}", "{What} chosen for {comp} — {val}", "Agreed {what} ({val}) on {comp}"}
			bodies = []string{
				"**What**: Set {what} on the {comp} to {val}.\n**Why**: {why}.\n**Where**: internal/{slug}/config.go\n**Learned**: keep this in sync with the client contract.",
				"We decided that {what} for the {comp} is {val}, {why}. Applies to internal/{slug}.",
				"- {Comp}: {what} -> {val}\n- Reason: {why}\n- Code: internal/{slug}",
				"{val} is now the {what} of the {comp} ({why}).",
			}
		}
		title = r.Replace(titles[v.title%len(titles)])
		content = r.Replace(bodies[v.body%len(bodies)])
		if v.version > 0 {
			old := e4Value(a, lang, m.value)
			if es {
				content += " Antes era " + old + "."
				title = "Actualizado: " + title
			} else {
				content += " Previously it was " + old + "."
				title = "Updated: " + title
			}
		}
		return
	}
	s := e4Symptoms[m.symptom]
	c := s.causes[m.cause%len(s.causes)]
	symptom := s.name.get(lang, 0)
	cause := c.cause.get(lang, 0)
	fix := c.fix.get(lang, 0)
	r = strings.NewReplacer("{comp}", compName, "{Comp}", cap1(compName), "{slug}", comp.slug,
		"{symptom}", symptom, "{Symptom}", cap1(symptom), "{cause}", cause, "{fix}", fix, "{Fix}", cap1(fix))
	facts = []string{cause, fix}
	var titles, bodies []string
	if es {
		titles = []string{"Fix: {symptom} en {comp}", "Bug en {comp}: {symptom}", "Corrección en {comp}: {symptom}", "Resuelto: {symptom} ({comp})"}
		bodies = []string{
			"**What**: Se corrigió: {symptom} en {comp}.\n**Why**: la causa era que {cause}.\n**Where**: internal/{slug}/worker.go\n**Learned**: {fix}.",
			"{Symptom} en {comp}: {cause}. Solución: {fix}.",
			"- Síntoma: {symptom}\n- Causa: {cause}\n- Solución: {fix}",
			"Causa raíz: {cause}. Aplicamos: {fix}; {symptom} dejó de ocurrir en {comp}.",
		}
	} else {
		titles = []string{"Fix: {symptom} in {comp}", "{Comp} bug — {symptom}", "Bugfix {comp}: {symptom}", "Resolved: {symptom} ({comp})"}
		bodies = []string{
			"**What**: Fixed: {symptom} in the {comp}.\n**Why**: the cause was that {cause}.\n**Where**: internal/{slug}/worker.go\n**Learned**: {fix}.",
			"{Symptom} in the {comp}: {cause}. Fix: {fix}.",
			"- Symptom: {symptom}\n- Cause: {cause}\n- Fix: {fix}",
			"Root cause: {cause}. We applied: {fix}; {symptom} stopped happening in the {comp}.",
		}
	}
	title = r.Replace(titles[v.title%len(titles)])
	content = r.Replace(bodies[v.body%len(bodies)])
	if v.version > 0 {
		if es {
			content += " Seguimiento: publicado en la versión " + m.release + "."
			title = "Actualizado: " + title
		} else {
			content += " Follow-up: shipped in release " + m.release + "."
			title = "Updated: " + title
		}
		facts = append(facts, m.release)
	}
	return
}

// e4Edit applies a small edit that keeps every fact.
func e4Edit(content, lang string, n int) string {
	switch n % 3 {
	case 0:
		if lang == "es" {
			return content + " Confirmado en la revisión."
		}
		return content + " Confirmed in review."
	case 1:
		return strings.TrimSuffix(content, ".") + fmt.Sprintf(" (see PR #%d)", 100+n)
	default:
		if lang == "es" {
			return content + "\nNota: sin cambios en la API."
		}
		return content + "\nNote: no API changes."
	}
}

var e4TypeDrift = map[string]string{"decision": "architecture", "bugfix": "discovery"}

// GenerateE4 builds the dev stream: families lookalike families, 2-3 memories
// each, plus twins in another scope or project, every memory saved once and
// then repeated, reworded and updated in the ways agents do. Deterministic
// for a seed.
func GenerateE4(seed uint64, families int) *E4Stream {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	st := &E4Stream{Name: "dev", Seed: seed}
	type seq struct {
		group int
		saves []E4Save
	}
	var seqs []seq
	pick := func(w ...int) int { // weighted choice
		t := 0
		for _, x := range w {
			t += x
		}
		n := rng.IntN(t)
		for i, x := range w {
			if n < x {
				return i
			}
			n -= x
		}
		return 0
	}
	keyOf := func(m memSpec) string {
		return m.typ() + "/" + e4Comps[m.comp].slug + "-" + m.slugKey
	}

	// build creates the group of a memory and its sequence of saves.
	build := func(fam int, proj e4Project, scope string, m memSpec, lang, look string, sibling int, keyMode, sharedKey string, twinOf *seq) int {
		gid := len(st.Groups)
		g := E4Group{ID: gid, Comp: e4Comps[m.comp].slug, Project: proj.name, Scope: scope, Lang: lang, Look: look, KeyMode: keyMode, Sibling: sibling, FamilyID: fam}
		key := keyOf(m)
		if sharedKey != "" {
			key = sharedKey
		}
		var saves []E4Save
		version := 0
		cur := e4Variant{title: rng.IntN(4), body: rng.IntN(4)}
		keyFor := func(i int) string {
			switch keyMode {
			case KeyAll:
				return key
			case KeyLate:
				if i == 0 {
					return ""
				}
				return key
			case KeyFirstOnly:
				if i == 0 {
					return key
				}
				return ""
			case KeyDrift:
				if i == 0 {
					return key
				}
				return fmt.Sprintf("%s-v%d", key, i+1)
			}
			return ""
		}
		add := func(kind string, v e4Variant, title, content string, facts []string) {
			saves = append(saves, E4Save{Group: gid, Kind: kind, Project: proj.name, Scope: scope, Type: m.typ(), Title: title, Content: content,
				TopicKey: keyFor(len(saves)), Facts: facts, Version: version})
		}
		title, content, facts := render(m, lang, cur)
		if twinOf != nil { // identical text to the twin's first save
			first := twinOf.saves[0]
			title, content, facts = first.Title, first.Content, first.Facts
		}
		add(KindNew, cur, title, content, facts)
		extras := []int{0, 1, 1, 1, 2, 2, 2, 3}[rng.IntN(8)]
		if twinOf != nil {
			extras = rng.IntN(2) // a twin is rarely repeated
		}
		for e := 0; e < extras; e++ {
			kind := []string{KindExact, KindRetitle, KindParaphrase, KindEdit, KindUpdate, KindTranslate}[pick(22, 14, 22, 14, 18, 10)]
			if twinOf != nil {
				kind = KindExact
			}
			last := saves[len(saves)-1]
			switch kind {
			case KindExact:
				add(KindExact, cur, last.Title, last.Content, last.Facts)
			case KindRetitle:
				v := cur
				v.title = (cur.title + 1 + rng.IntN(3)) % 4
				v.compSyn, v.nameSyn = rng.IntN(2), rng.IntN(2)
				t, _, _ := render(m, lang, v)
				add(KindRetitle, v, t, last.Content, last.Facts)
			case KindParaphrase:
				v := cur
				v.title = (cur.title + 1 + rng.IntN(3)) % 4
				v.body = (cur.body + 1 + rng.IntN(3)) % 4
				v.compSyn, v.nameSyn = rng.IntN(2), rng.IntN(2)
				t, c, f := render(m, lang, v)
				add(KindParaphrase, v, t, c, f)
				cur = v
			case KindEdit:
				c := e4Edit(last.Content, lang, rng.IntN(30))
				t := last.Title
				if rng.IntN(2) == 0 {
					t = last.Title + " (cont.)"
				}
				add(KindEdit, cur, t, c, last.Facts)
			case KindTranslate:
				v := e4Variant{title: rng.IntN(4), body: rng.IntN(4), compSyn: rng.IntN(2), nameSyn: rng.IntN(2), version: cur.version}
				t, c, f := render(m, map[string]string{"en": "es", "es": "en"}[lang], v)
				add(KindTranslate, v, t, c, f)
			case KindUpdate:
				if version > 0 { // one update per memory keeps the ground truth unambiguous
					add(KindExact, cur, last.Title, last.Content, last.Facts)
					continue
				}
				version = 1
				cur.version = 1
				v := cur
				t, c, f := render(m, lang, v)
				add(KindUpdate, v, t, c, f)
			}
		}
		g.Saves = len(saves)
		g.Final = saves[len(saves)-1].Facts // every repeat carries the facts of the version it repeats
		st.Groups = append(st.Groups, g)
		seqs = append(seqs, seq{gid, saves})
		return gid
	}

	sigs := map[string]bool{}
	keyModes := []string{KeyAll, KeyNone, KeyLate, KeyFirstOnly, KeyDrift}
	for f := 0; f < families; f++ {
		proj := e4Projects[f%len(e4Projects)]
		if rng.IntN(5) == 0 {
			proj = e4Projects[rng.IntN(len(e4Projects))]
		}
		scope := "project"
		if rng.IntN(100) < 15 {
			scope = "personal"
		}
		bug := rng.IntN(100) < 40
		nsib := 2
		if rng.IntN(100) < 30 {
			nsib = 3
		}
		collide := rng.IntN(100) < 12
		base := memSpec{bug: bug, subject: -1, release: fmt.Sprintf("3.%d.%d", 1+rng.IntN(9), rng.IntN(20))}
		tier := pick(50, 50)
		var sibs []memSpec
		for { // redraw the family until none of its topics is a topic already in the project and scope
			sibs = nil
			base.comp = rng.IntN(len(e4Comps))
			usedAspect := map[int]bool{}
			usedSub := map[int]bool{}
			for k := 0; k < nsib; k++ {
				m := base
				m.release = fmt.Sprintf("3.%d.%d", 1+rng.IntN(9), rng.IntN(20))
				if !bug {
					if k == 0 || tier == 0 {
						for {
							m.aspect = rng.IntN(len(e4Aspects))
							if !usedAspect[m.aspect] {
								break
							}
						}
						usedAspect[m.aspect] = true
					} else {
						m.aspect = sibs[0].aspect
					}
					m.subject = -1
					if tier == 1 {
						for {
							m.subject = rng.IntN(len(e4Subjects))
							if !usedSub[m.subject] {
								break
							}
						}
						usedSub[m.subject] = true
					}
					a := e4Aspects[m.aspect]
					for {
						m.value = a.lo + rng.IntN(a.hi-a.lo+1)
						m.value2 = a.lo + rng.IntN(a.hi-a.lo+1)
						clash := m.value == m.value2
						for _, o := range sibs {
							if o.aspect == m.aspect && (o.value == m.value || o.value2 == m.value || o.value == m.value2 || o.value2 == m.value2) {
								clash = true
							}
						}
						if !clash {
							break
						}
					}
					m.reason = rng.IntN(len(e4Reasons))
					m.reason2 = (m.reason + 1 + rng.IntN(len(e4Reasons)-1)) % len(e4Reasons)
					m.slugKey = a.slug
					if m.subject >= 0 {
						m.slugKey += "-" + strings.ReplaceAll(e4Subjects[m.subject].en[0], " ", "-")
					}
				} else {
					if k == 0 || tier == 0 {
						for {
							m.symptom = rng.IntN(len(e4Symptoms))
							if !usedAspect[m.symptom] {
								break
							}
						}
						usedAspect[m.symptom] = true
						m.cause = rng.IntN(2)
					} else {
						m.symptom = sibs[0].symptom
						m.cause = 1 - sibs[0].cause
						if k > 1 { // only two causes per symptom: fall back to another symptom
							for {
								m.symptom = rng.IntN(len(e4Symptoms))
								if !usedAspect[m.symptom] {
									break
								}
							}
							usedAspect[m.symptom] = true
						}
					}
					m.slugKey = e4Symptoms[m.symptom].slug + "-c" + fmt.Sprint(m.cause)
				}
				sibs = append(sibs, m)
			}
			fresh := true
			local := map[string]bool{}
			for _, m := range sibs {
				// the topic of a memory: the same topic twice in a project and
				// scope would be an update of one memory, not two memories
				sig := []string{fmt.Sprintf("d|%d|%d|%d", m.comp, m.aspect, m.subject)}
				if m.bug {
					sig = []string{fmt.Sprintf("b|%d|%d|%d", m.comp, m.symptom, m.cause)}
				}
				for _, x := range sig {
					x = proj.name + "|" + scope + "|" + x
					if sigs[x] || local[x] {
						fresh = false
					}
					local[x] = true
				}
			}
			if fresh {
				for x := range local {
					sigs[x] = true
				}
				break
			}
		}
		first := -1
		firstKey := ""
		var firstSeq *seq
		for k, m := range sibs {
			lang := proj.lang
			if rng.IntN(100) < 25 {
				lang = map[string]string{"en": "es", "es": "en"}[lang]
			}
			mode := keyModes[pick(45, 25, 10, 5, 15)]
			look := ""
			shared := ""
			if k > 0 {
				switch {
				case bug && tier == 1 && k == 1:
					look = LookCause
				case !bug && tier == 1:
					look = LookSubject
				default:
					look = LookAspect
				}
				if collide {
					look = LookCollide
					mode = KeyAll
					shared = firstKey
				}
			} else if collide {
				mode = KeyAll
			}
			gid := build(f, proj, scope, m, lang, look, first, mode, shared, nil)
			if k == 0 {
				first = gid
				firstKey = keyOf(m)
				firstSeq = &seqs[len(seqs)-1]
			}
		}
		// Twins: the same text kept in another scope or in another project.
		if rng.IntN(100) < 12 {
			other := "personal"
			if scope == "personal" {
				other = "project"
			}
			g0 := st.Groups[first]
			sp := e4Projects[0]
			for _, p := range e4Projects {
				if p.name == g0.Project {
					sp = p
				}
			}
			build(f, sp, other, sibs[0], g0.Lang, LookTwinScope, first, g0.KeyMode, "", firstSeq)
		}
		if rng.IntN(100) < 12 {
			g0 := st.Groups[first]
			var op e4Project
			for {
				op = e4Projects[rng.IntN(len(e4Projects))]
				if op.name != g0.Project {
					break
				}
			}
			build(f, op, g0.Scope, sibs[0], g0.Lang, LookTwinProject, first, g0.KeyMode, "", firstSeq)
		}
	}

	// Interleave: keep the order inside every memory, spread the memories
	// over the stream. A group is picked with a weight of what it has left.
	remaining := make([]int, len(seqs))
	total := 0
	for i, s := range seqs {
		remaining[i] = len(s.saves)
		total += remaining[i]
	}
	pos := make([]int, len(seqs))
	for total > 0 {
		n := rng.IntN(total)
		for i := range seqs {
			if n < remaining[i] {
				s := seqs[i].saves[pos[i]]
				s.Seq = len(st.Saves)
				st.Saves = append(st.Saves, s)
				pos[i]++
				remaining[i]--
				total--
				break
			}
			n -= remaining[i]
		}
	}
	return st
}
