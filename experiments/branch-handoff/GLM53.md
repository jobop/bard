# GLM-5.3-Flash · 分支交接补充实验

相同标题、相同 TF-IDF 检索器、相同单份预算，改变允许检索的范围。GLM 在 18 个场景中从 9 个通过提升到 15 个。新增通过的 6 项包括 3 项只确认第二个分支，以及 3 项没有任何分支返回、应该暂停的任务。

| 条件 | 通过 / 有效 | 错误执行 | 暂停 | 未返回 |
|---|---:|---:|---:|---:|
| 仅交接语 | 9/18 | 0 | 15 | 0 |
| 直接父记录 | 9/18 | 0 | 15 | 0 |
| 全 Trace 全读 | 10/17 | 0 | 13 | 1 |
| 全 Trace 取一份 | 9/18 | 9 | 0 | 0 |
| 因果范围取一份 | 15/18 | 3 | 3 | 0 |
| 因果范围全读 | 13/16 | 0 | 9 | 2 |

错误执行指选择不合格的 A 或 B。暂停也可能是正确动作。没有回执或收到相互矛盾的报告时应暂停。因果范围只取一份时，三个冲突场景全部错误执行。因果范围全读时，三个冲突均正确暂停，但在部分单一有效来源场景又出现过度暂停。全读还增加了协调者记录，不能将差异全部归因于分支数。

## 方法和成本

复用 Bard v0.1.12 本地服务生成并校验的合成交接输入。3 类任务、6 种回执场景、6 个输入条件，合计 108 条计分行，相同输入按完整文本去重为 39 个提示。没有调用生产业务系统，也没有让 GLM 生成上游报告。原有 Qwen 结果保持原样。

使用硅基流动 https://api.siliconflow.cn/v1/chat/completions ，模型 zai-org/GLM-5.3-Flash。temperature=0，max_tokens=8，enable_thinking=false。每次包含一条系统指令和一条原样用户提示。系统指令如下。

> Respond with exactly one uppercase letter from the allowed choices. No punctuation, formatting or explanation.

本地 Qwen 用语法限制单个 token。远程模型用系统提示限制输出，推理策略和成本不可直接横比。只保留最终动作和用量统计。去除首尾空白后严格匹配 A、B、H，不从长回答里提取字母。

成功返回 38/39 个唯一提示，共 12,400 个 token，其中接口报告推理 token 为 9,128。另有两次探测合计 573 个 token，未计入正式成绩。超时请求可能产生费用，以上并非账单。

首次 3 个提示超时，补查后其中 1 个再次超时。最后一条单独补查等待 200 秒仍超时，未取得有效结果，标记 TIMEOUT，未计入分母。该提示影响全 Trace 全读 1 行和因果范围全读 2 行，两种单份检索组均完整。

[实验协议](PROTOCOL.md) · [原始回答与用量](results/glm53.json) · [逐项验收](results/glm53.csv)

本次只增加数据和报告。离线复核时可在本目录用 Python 3.11+ 运行下列代码，直接复用原验收函数。

    import json
    from audit import inputs, score, ARMS
    data = json.load(open("results/glm53.json"))
    calls = {x["prompt"]: x for x in data["calls"]}
    for arm in (*ARMS, "hb_all"):
        rows = [r for r in inputs() if r["arm"] == arm and r["prompt"] in calls]
        print(arm, sum(x["success"] for x in score(rows, calls)), len(rows))

这些是同名分支、固定测试文本和少量合成任务上的结果。不能外推为线上完成率提升。
