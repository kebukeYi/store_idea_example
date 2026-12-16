小红书自研存储仍在持续迭代。
未来将打通对象与文件访问，让同一份数据既可通过 S3 访问，也可通过 RedFuse 提供的 POSIX 接口访问，
覆盖 AI 数据采集、清洗、训练与部署流程，减少不同访问方式之间的数据复制。
面向索引构建等场景，计划为 Bucket 引入层级命名空间：
HNS（层级命名空间）管理目录层级、父子关系与路径查找，
FNS（扁平命名空间）管理对象元数据与位置索引，共同支撑目录管理与大规模目录重命名需求。

同时，将现有的跨引擎数据流转能力扩展到这些场景，
通过 SSD、HDD 与云上引擎之间的沉降和置换，
兼顾时延、带宽与成本。

实现:
basicStore:<blobId, data>;
fns: 对象存储, 维护kv <flatKey, objectId>, <objectId, blobId>;
hns: 文件存储, ①维护kv<flatKey,node>, ②依靠fns.<node.objectId, blobId>;
