---
name: yaji-weekly-acceptance
description: 用本地脚本把合成记录转换成可校验的 Markdown 周报；适用于雅集双客户端验收。
---

# 周报速写

使用者：本包不需要安装依赖或联网。解包并检查脚本后，在用户允许的测试目录用 Python 3 生成实际交付文件：

```sh
python3 <解包目录>/weekly.py input.json > weekly.md
```

输入是有序的 `{title, owner}` 项目列表；`owner` 可缺省、为空白或为 null。输出包含 `# 本周进展`，每项一行。例如 `- 盘点样本（负责人：陈桥）`。缺少负责人时应写 `（负责人：待分配）`，不得猜测或继承上一项负责人。
