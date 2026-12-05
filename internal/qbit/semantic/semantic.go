// Package semantic is qbit-jay's opt-in local embedding model (M4): a pure-Go,
// no-CGO port of model2vec's static embeddings, the pinned download that
// installs it, and the vector format kept in the store's reserved embedding
// columns. Nothing here touches the network except Install, and nothing here
// is read unless QBIT_JAY_SEMANTIC=auto and a model is installed.
package semantic

import "path/filepath"

// ModelName is the model qbit-jay installs: minishlab/potion-multilingual-128M
// (model2vec static embeddings distilled from bge-m3, 101 languages, MIT).
const ModelName = "potion-multilingual-128M"

// ModelDir is where the model lives under the data directory.
func ModelDir(dataDir string) string {
	return filepath.Join(dataDir, "semantic", ModelName)
}
