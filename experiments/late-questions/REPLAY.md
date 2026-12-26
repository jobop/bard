# Replaying the late-question study

The primary study uses 12 cases with 36 authored analyst logs. The question writers worked only after the handoffs were saved. The 36 second questions are an additional exploratory set. All answers are saved Codex agent judgments. No credentials, raw orders, model weights or external inference calls are needed.

## Offline checks

Run from this directory under Python 3.12, with assertions enabled.

    bash verify.sh
    python3 -B readers.py /tmp/late-question-packets
    python3 -B dashboard.py .

The first command regenerates the paired statistics, checks primary and additional answer files, verifies quote substrings and budget and group constraints, and compares the resulting matrices and manifests with the archived outputs. The second reconstructs the main reader packets with opaque question codes. The last builds a self-contained Chinese HTML report in the directory containing the generator.

## Local integration

Use a separate checkout of https://github.com/jobop/bard at v0.1.12 (a8311a9e1d86018367cc59104eea5db43ffc9d7d). Go 1.23 or later and the tagged SDK are needed. From the experiment directory with BARD_ROOT set to the checkout, run

    LAB=$(mktemp -d)
    (cd "$BARD_ROOT" && go build -o "$LAB/bard" ./cmd/bard)
    PYTHONPATH="$BARD_ROOT/sdk/python" bash verify.sh --bard "$LAB/bard"
    python3 -B sources/releases/verify_sources.py "$BARD_ROOT" --sdk-tests

The optional release-tree checks need all six tags plus Node.js 22.13 or later. The live replay starts disposable loopback services. It publishes the notes, closes producers, verifies all direct and SDK reads and checks primary selections. All three workers are acknowledged before review. The only non-readable entry is the unpublished coordinator. Complete transport validation runs separately from ranker input. Request reconstruction uses the frozen case text whose bytes match the bodies returned over HTTP. No wall-clock timing or independent deployment benefit is inferred.

## Data, stage checks and roles

- See the provenance notes in each sources subdirectory for licensing, external file digests and instructions. Run the regeneration scripts in scratch copies. Compare the generated cases.json with the corresponding sources file. Retail and flight tasks use calculated facts alongside editorial choices and text. A signature test cannot independently prove an upgrade recommendation.
- data/ledger.json records a local order of stages. For paths with several versions only the last hash is validated. Before commissioning questions, a dry run revealed the coordinator descriptor without a readable body. We filtered it and tightened the excerpt length from 85 words to the shorter actual handoff. The final code is included. This is an internal run log, not externally attested preregistration.
- data/questions.json preserves the questions and strata. The first stakeholder question asks about the main outcome, the second one about an operational check. The grounded probes follow the three record indices. These indices are never supplied to a scored reader. data/key.json contains ordinary labels, proof fragments and explanations for UNKNOWN. The evidence field is one source, not an exhaustive list of all mentions.
- The primary comparison fixed in PLAN.md is the brief versus the excerpt on the answerable stakeholder set. The key was written before the answers. The first agent making stakeholder labels saw all available texts. The probe writer supplied targets with verbatim support. For exact scoring see metric.py. The controls apply a single scoring rule across policies. Matching a target substring in a context is a weak diagnostic, never proof that its meaning is clear.
- results/answers.json maps reader contexts and opaque codes to strings. Record order and requested policy assignments can be rebuilt via readers.assignment(). A reader saw no other variant for that case but could receive multiple questions about exactly the same visible material. The contexts were fresh agent sessions in the same environment, with procedural read restrictions. No operating-system sandboxes separated agents. Model weights, sampling seeds and internal reasoning are unavailable. Offline verification checks calculations and saved outputs, not the authenticity of historical inference.
- Run sensitivity.py --prepare with an existing scratch folder to prepare the alternate packets and title menu. A preliminary selector input contained informative identifiers and was discarded. The scored title selector used shuffled options and opaque codes. Its choice.json is joined to already observed answers for all three alternatives. There is no separate end-to-end run for that policy.
- Run cross.py --select and cross.py --give with a scratch folder, then repeat with within.py. The former reconstructs the original 3-by-3 cross-question test. The latter holds the report fixed, uses a new fact per source and pairs each reused passage with a freshly chosen one. Identical passages reuse a single answer. whole.py --give reconstructs the complete-source diagnostic. Each generator uses the saved selector decisions. A selector saw the question and candidate texts, with no answer key. Within-source selectors chose one of three positions. The realized correct choice of source in all 36 original passages is checked explicitly.
- The selector comparisons and full-source diagnostic are post hoc. Their costs exclude upstream analysis, source discovery, retrieval and selection. The 36 follow-ups are purposively different from the initial questions. They cannot estimate the frequency or size of online improvements.
