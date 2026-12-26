"""CPU-only, single-token configuration decisions with a bounded action space."""

import argparse
import hashlib
import json
import time
from pathlib import Path


class Reader:
    def __init__(self, weights, actions="ABH", shared=None):
        import llama_cpp as ll

        self.model = (
            shared.model
            if shared
            else ll.Llama(
                model_path=str(weights),
                n_ctx=512,
                n_threads=1,
                n_threads_batch=1,
                seed=42,
                verbose=False,
            )
        )
        self.grammar = ll.LlamaGrammar.from_string(f"root ::= [{actions}]", verbose=False)
        if shared:
            self.data = dict(shared.data, calls=[])
        else:

            def sha(path):
                with path.open("rb") as f:
                    return hashlib.file_digest(f, "sha256").hexdigest()

            self.data = {"model_sha256": sha(weights), "llama_cpp": ll.__version__, "calls": []}
            if weights.name.endswith("-00001-of-00002.gguf"):
                second = weights.with_name(weights.name.replace("-00001-of-", "-00002-of-"))
                self.data["second_sha256"] = sha(second)
        self.cache = {}
        self.actions = actions

    def __call__(self, prompt):
        if prompt in self.cache:
            return self.cache[prompt]
        raw = "<|im_start|>user\n" + prompt + "<|im_end|>\n<|im_start|>assistant\n"
        tokens = self.model.tokenize(raw.encode(), add_bos=False, special=True)
        start = time.monotonic()
        response = self.model(tokens, max_tokens=1, grammar=self.grammar, temperature=0)
        elapsed = time.monotonic() - start
        answer = response["choices"][0]["text"]
        if answer not in list(self.actions):
            raise ValueError(repr(answer))
        self.data["calls"].append(
            dict(prompt=prompt, answer=answer, seconds=round(elapsed, 3), **response["usage"])
        )
        self.cache[prompt] = answer
        print(len(self.cache), answer, round(elapsed, 2), flush=True)
        return answer


def main():
    from audit import inputs

    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("weights", type=Path)
    parser.add_argument("out", type=Path)
    args = parser.parse_args()
    rows = inputs()
    primary = {r["prompt"] for r in rows if r["arm"] != "hb_all"}
    more = {r["prompt"] for r in rows} - primary
    reader = Reader(args.weights)
    for prompts in (primary, more):
        reader.model.reset()
        for prompt in sorted(prompts):
            reader(prompt)
    args.out.write_text(json.dumps(reader.data, indent=2) + "\n")


if __name__ == "__main__":
    main()
