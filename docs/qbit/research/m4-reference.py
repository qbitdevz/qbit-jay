import json, sys
import numpy as np
from model2vec import StaticModel
model_dir, ref_dir = sys.argv[1], sys.argv[2]
m = StaticModel.from_pretrained(model_dir)
texts = json.load(open(ref_dir + "/texts.json", encoding="utf8"))
vecs = m.encode(texts)
ids = [m.tokenizer.encode(t, add_special_tokens=False).ids if t else [] for t in texts]
json.dump({"vecs": [list(map(float, v)) for v in vecs], "ids": ids}, open(ref_dir + "/vecs.json", "w"))
print("python model2vec", len(texts), "texts", vecs.shape)
