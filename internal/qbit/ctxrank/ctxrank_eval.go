//go:build eval

package ctxrank

// ClearCache empties the git signal cache so the context evaluator can
// measure a cold `git status` on every call. Only built with -tags eval.
func ClearCache() {
	cacheMu.Lock()
	cache = map[string]cacheEntry{}
	cacheMu.Unlock()
}
