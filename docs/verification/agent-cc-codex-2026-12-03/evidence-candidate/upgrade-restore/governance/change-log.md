# 备份后治理变更记录（独立于备份，恢复后用于对账重放）

## GOV-SRC
{
  "privatize": {
    "workId": "wk_seedtitlehelper",
    "http": 200,
    "operationId": "op_dl0anpnd5chd4bo95gt0"
  },
  "takedown": {
    "workId": "wk_seedcityindex",
    "http": 200,
    "actionId": "wma_3cl0hbbket5jj1rn80mg"
  },
  "disable": {
    "userId": "usr_seedmingjing",
    "http": 200
  }
}

## GOV-RPL
{
  "privatize": {
    "workId": "wk_seedtitlehelper",
    "http": 200,
    "operationId": "op_v179h0cu47o5940k8kv0"
  },
  "takedown": {
    "workId": "wk_seedcityindex",
    "http": 200,
    "actionId": "wma_j2aesl4pr1d7u08tt8fg"
  },
  "disable": {
    "userId": "usr_seedmingjing",
    "http": 200
  }
}

说明：下架作品 wk_seedcityindex、转私作品 wk_seedtitlehelper、停用账号 usr_seedmingjing。
恢复快照早于这些变更，因此恢复后必须先观察 RPO 缺口，再用本记录重放；重放后匿名访问与停用账号均被拒绝。
