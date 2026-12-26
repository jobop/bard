# 复现

## 离线校验

进入 branch-handoff 目录。仅需 Python 3.11+ 标准库，不启动服务，不访问网络。

    python3 -B -m unittest -v
    python3 -B verify.py
    python3 -B paper_check.py
    python3 -B balanced.py
    python3 -B compact.py
    python3 -B forks.py

paper_check.py 核对 Qwen 和 GLM 的计分行、相同输入对应的可达成绩及超时记录。balanced.py 和 compact.py 复核追加场景与双标记决策。forks.py 对照派发顺序校验四分支的留存结果。

verify.py 重新执行本地验收，检查运行清单、候选范围、选中记录、模型指纹字段、提示覆盖和 token 合计，重建两份 CSV，逐条回放工具反馈与审核结果。它不能证明历史推理来源或重现耗时。原始 JSON 保存了提示和模型输出，manifest.json 记录主实验每次的候选、读取来源与提示，results/all-visible.json 为追加对照。

## 启动真实服务重跑

在 Bard 仓库根目录使用 Bash、Go 1.23+ 和 Python 3.12。独立压缩包可解压到 https://github.com/jobop/bard 的 v0.1.12 仓库根目录。始终在临时目录中重跑，保留本次原始材料。

    set -eu
    ROOT="$PWD"
    LAB=$(mktemp -d)
    export PYTHONPATH="$ROOT/sdk/python"
    go build -o "$LAB/bard" ./cmd/bard
    cp -R experiments/branch-handoff "$LAB/run"
    cd "$LAB/run"
    python3 -B study.py "$LAB/bard" manifest.json
    python3 -B control.py "$LAB/bard" > results/rules.csv
    cmp manifest.json "$ROOT/experiments/branch-handoff/manifest.json"
    python3 -B verify.py
    python3 -B balanced.py --bard "$LAB/bard"
    python3 -B forks.py --bard "$LAB/bard"

只运行以上步骤时，服务交接、读取及规则对照重新执行，模型输出仍使用保存的记录。实验脚本只在回环地址启动服务。首次执行 Go 构建可能下载依赖。

## 重新推理

继续使用同一个 Bash 会话。以下命令会下载约 6.3 GB 的官方 GGUF，另需 Python 依赖、模型内存和 Go 构建空间。没有 GPU 或付费 API 要求。两个 7B 分片需放在同一个目录，文件名保持不变。

    python3 -m venv "$LAB/venv"
    source "$LAB/venv/bin/activate"
    python -m pip install --only-binary=:all: --extra-index-url https://abetlen.github.io/llama-cpp-python/whl/cpu llama-cpp-python==0.3.38
    base=https://huggingface.co/Qwen
    m05="$LAB/qwen2.5-0.5b-instruct-q4_k_m.gguf"
    m15="$LAB/qwen2.5-1.5b-instruct-q4_k_m.gguf"
    m7="$LAB/qwen2.5-7b-instruct-q4_k_m-00001-of-00002.gguf"
    m72="$LAB/qwen2.5-7b-instruct-q4_k_m-00002-of-00002.gguf"
    curl -fL "$base/Qwen2.5-0.5B-Instruct-GGUF/resolve/9217f5db79a29953eb74d5343926648285ec7e67/$(basename "$m05")" -o "$m05"
    curl -fL "$base/Qwen2.5-1.5B-Instruct-GGUF/resolve/91cad51170dc346986eccefdc2dd33a9da36ead9/$(basename "$m15")" -o "$m15"
    for part in "$m7" "$m72"; do
      curl -fL "$base/Qwen2.5-7B-Instruct-GGUF/resolve/bb5d59e06d9551d752d08b292a50eb208b07ab1f/$(basename "$part")" -o "$part"
    done
    sha256sum "$m05" "$m15" "$m7" "$m72"

核对 audit.py 中保存的 SHA-256 后执行。重新推理会替换临时副本里的结果。温度为零也不保证不同 CPU 指令或量化后端完全一致。

    python -B infer.py "$m05" results/qwen05.json
    python -B infer.py "$m15" results/qwen15.json
    python -B infer.py "$m7" results/qwen7.json
    python -B team.py "$LAB/bard" "$m05" "$m15" results/team.json
    python -B team.py "$LAB/bard" "$m7" "$m7" results/team7.json
    python -B audit.py > results/decisions.csv
    python -B verify.py
    diff -u "$ROOT/experiments/branch-handoff/results/decisions.csv" results/decisions.csv

results/team*.json 内有 worker、reviewer 两个调用列表和 rows 计分行。results/qwen*.json 保存每个唯一提示的输出。seconds 为本次推理墙钟秒数，仅供排障。两种规模较小的模型分两批生成主实验和追加对照，重跑程序在批次之间重置推理上下文。
