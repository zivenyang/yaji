# INVALID：脚本提前中止但旧 finalize 误写 PASS

- 原因：脚本在 yajid 重启阶段因 bash 变量解析错误中止；旧版 finalize 在矩阵未执行时仍写 PASS。
- 处置：该目录仅作审计痕迹，不代表任何验收结论；已修复 finalize（矩阵未执行 → BLOCKED），
  后续有效证据使用新 run ID 目录。请勿引用本目录 result.txt。
