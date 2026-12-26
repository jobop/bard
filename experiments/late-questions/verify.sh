#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
python3 -B -m unittest -v test_replay
python3 -B score.py
python3 -B sensitivity.py
python3 -B cross.py
python3 -B within.py
python3 -B whole.py
python3 -B handoff.py --freeze "$@"
python3 -B handoff.py "$@"
