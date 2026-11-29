# 历史 Cards Runtime 的受限解释

仅供 UI 1.13–1.16 的原已发布快照和在途执行。原 Runtime 的 SHA-256 必须为 `4b7947e8673b2b87a280d8daffb6bb7e002158b106e6407da250ae9500a26c59`；真实 1.13 载体发布已核验此摘要。原快照不改写，原 DOM 脚本不再执行；此归档 Worker 保留其翻页、滚动、选中和预取策略。未知 Runtime 拒绝展示。

原 Worker 保存在 [插件的版本归档](../../../../plugin/intelligentui/legacyv1/cards-worker.js)。采用相同字节的包通过正式 Worker 协议发布。Host 的历史适配入口仍只识别上述摘要；待对应冻结图、在途执行、已发布引用和使用该文件的包版本退役后删除归档。后续包版本可独立发布其他 Worker。
