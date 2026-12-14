# ZSet 模块设计

## 1. 模块概述

### 1.1 定义

ZSet（有序集合）中的成员唯一，每个成员关联一个分数。集合按分数升序排列，同分时按成员的原始字节升序排列。

### 1.2 定位

[zset 包](../../repositories/mini/redis-go/types/zset/zset.go) 是 redis-go 中实现有序集合的数据类型包。每个集合实例对应一个 Redis 键的值。

### 1.3 背景

积分排行榜既要按成员查询积分，也要按积分顺序读取榜单。[Redis 学习计划](redis.md) 将实现跳表列为首个任务，因此首版采用字典和跳表，分别支持这两类查询。

### 1.4 目标

以 Redis 8.12.2 为参照，验证 `ZADD`、`ZREM`、`ZSCORE`、`ZCARD`、`ZRANK` 和 `ZRANGE` 这 6 个命令在对照用例中的结果。成员改分后，分数、排名和榜单位置应保持一致，成员总数应保持不变。

### 1.5 职责

- 新增、更新和删除成员，保证成员唯一并维护排序。
- 查询成员分数、升序排名和集合成员总数。
- 按排名或分数读取区间。对应的 `ZRANGE` 命令默认按排名查询，指定 `BYSCORE` 时按分数查询。
- 通过 `Encoding()` 查询集合的编码标识。

### 1.6 边界

命令层解析参数、汇总多成员操作的结果并生成响应。数据库层管理键、处理类型错误，在最后一个成员删除后移除空键。调用方保证对同一集合的访问串行执行。

首版实现上述 6 个命令的基础形式，`ZRANGE` 支持 `BYSCORE` 和 `WITHSCORES`。其他选项、其他编码及编码转换暂不实现。实验对照命令结果，允许两端使用不同编码。

### 1.7 依赖

首版用 Go 内置的 `map` 按成员定位节点，用跳表维护顺序和跨度。两者由跳表编码的实现共同管理，调用方通过 `*ZSet` 操作集合。

## 2. 接口设计

### 2.1 公开类型与构造函数

调用方通过 `zset.New()` 创建空集合，返回值为 `*ZSet`。`ZSet` 是公开结构体，内部仅持有当前编码实现。

```go
type ZSet struct {
    enc encoding
}

type Entry struct {
    Member string
    Score  float64
}

type ScoreBound struct {
    Value     float64
    Exclusive bool
}

type Encoding string

const (
    EncodingListpack Encoding = "listpack"
    EncodingSkiplist Encoding = "skiplist"
    EncodingBTree    Encoding = "btree"
)
```

`Entry` 是查询时的值副本。`ScoreBound` 默认包含边界，`Exclusive` 为 true 时排除边界。分数允许正负无穷，禁止 `NaN`。命令层在调用范围查询前校验上下界。

### 2.2 集合操作

`*ZSet` 提供 7 个数据操作方法，覆盖 6 个命令。下表给出首版跳表编码的平均时间复杂度。N 为成员总数，M 为返回的成员数，写操作按单个成员计算。

| 命令 | 方法签名 | 返回语义 | 平均时间复杂度 |
| --- | --- | --- | --- |
| `ZADD` | `Add(member string, score float64) (bool, error)` | 仅新增时返回 true，非法分数返回错误 | O(log N) |
| `ZREM` | `Remove(member string) bool` | 仅实际删除时返回 true | O(log N) |
| `ZSCORE` | `Score(member string) (float64, bool)` | 分数和成员是否存在 | O(1) |
| `ZCARD` | `Len() int` | 成员总数 | O(1) |
| `ZRANK` | `Rank(member string) (int, bool)` | 从 0 开始的升序排名和成员是否存在 | O(log N) |
| `ZRANGE` | `RangeByRank(start, stop int) []Entry` | 排名闭区间内的成员和分数 | O(log N + M) |
| `ZRANGE … BYSCORE` | `RangeByScore(min, max ScoreBound) []Entry` | 分数范围内的成员和分数 | O(log N + M) |

### 2.3 编码查询

`func (z *ZSet) Encoding() Encoding` 在 O(1) 时间内返回当前编码标识，取值与 Redis 的 `OBJECT ENCODING` 一致。首版始终返回 `EncodingSkiplist`。该方法用于诊断和测试，首版命令层仍只实现第 2.2 节的 6 个命令。

调用方通过 `zs := zset.New()` 创建集合，用 `zs.Encoding() == zset.EncodingSkiplist` 判断当前是否使用跳表。模块不提供设置编码或获取内部节点的公开方法。

## 3. 结构设计

### 3.1 文件组织

首版在 `repositories/mini/redis-go/types/zset/` 目录下规划 4 个实现文件和 3 个测试文件。

| 文件 | 职责 |
| --- | --- |
| `zset.go` | 定义 `ZSet`、`Entry` 和 `ScoreBound`，提供 `New` 和公开方法，将数据操作交给当前编码实现。 |
| `encoding.go` | 定义公开的 `Encoding` 类型及常量，以及包内的 `encoding` 接口。 |
| `skiplist_zset.go` | 实现 `skiplistZSet`，协调字典与跳表，保证成员唯一，维护两个索引的一致性。 |
| `skiplist.go` | 定义跳表、节点和层，实现节点插入、摘除、跨度维护、排名计算和区间定位。 |
| `skiplist_test.go` | 验证跳表的顺序、指针、跨度和排名。 |
| `skiplist_zset_test.go` | 验证字典与跳表共享节点，以及改分和删除后的索引一致性。 |
| `zset_test.go` | 从包外验证公开方法、编码查询、边界行为和第 5.3 节的对照用例。 |

### 3.2 Redis 对象与编码

一个有序集合键对应一个 `type = OBJ_ZSET` 的对象。`encoding` 标识存储方式，`ptr` 指向对应的数据。三种编码都支持按成员查分数和按顺序查区间，成员索引由各自的实现决定。

| 编码 | `ptr` 指向 | 成员查找 | 有序存储 | 源码函数前缀 |
| --- | --- | --- | --- | --- |
| `OBJ_ENCODING_LISTPACK` | `unsigned char *` | 顺序扫描，无独立字典 | 成员与分数成对排列 | `zzl` |
| `OBJ_ENCODING_SKIPLIST` | `zset *` | `dict` 索引跳表节点 | `zskiplist` | `zsl` |
| `OBJ_ENCODING_BTREE` | `zbtreeSet *` | 专用哈希索引 `member_index` | 按分数排序的 B+ 树 | `zbtree` |

Redis 8.12.2 的 [zsetTypeCreate](https://github.com/redis/redis/blob/8.12.2/src/t_zset.c#L1442-L1450) 在预计成员数和成员长度均不超过配置阈值时创建 listpack，否则创建 B+ 树。首版固定使用跳表，以便学习节点更新和跨度维护。可对照[对象创建](https://github.com/redis/redis/blob/8.12.2/src/object.c#L503-L525)和[三种编码的分数查询](https://github.com/redis/redis/blob/8.12.2/src/t_zset.c#L1707-L1724)。

### 3.3 私有编码接口

`ZSet` 将数据操作委托给私有字段 `enc`。`Encoding` 是公开的字符串类型，`encoding` 是包内接口。每个实现通过 `kind()` 返回自身标识，避免在 `ZSet` 中重复保存编码状态。

```go
type encoding interface {
    kind() Encoding
    Add(member string, score float64) (bool, error)
    Remove(member string) bool
    Score(member string) (float64, bool)
    Len() int
    Rank(member string) (int, bool)
    RangeByRank(start, stop int) []Entry
    RangeByScore(min, max ScoreBound) []Entry
}

func New() *ZSet {
    return &ZSet{enc: newSkiplistZSet()}
}

func (z *ZSet) Encoding() Encoding {
    return z.enc.kind()
}
```

`*skiplistZSet` 是首版唯一的编码实现，`kind()` 返回 `EncodingSkiplist`。

### 3.4 跳表编码与共享节点

Redis 的 [zset](https://github.com/redis/redis/blob/8.12.2/src/server.h#L1910-L1932) 包含 `dict` 和 `zsl`。[zsetDictType](https://github.com/redis/redis/blob/8.12.2/src/t_zset.c#L55-L65) 设置了 `no_value = 1`，字典以节点指针作为存储键，从节点内嵌的 SDS 提取成员用于哈希和比较，不另存分数。

Go 直接用成员字符串作为 map 的键，用节点指针作为值。以 Bob 和 Alice 为例，字典与跳表引用同一批节点。

```text
dict["Bob"] ───────┐             ┌── dict["Alice"]
                   ▼             ▼
level 0   head → [Bob, 80] → [Alice, 90] → nil
```

```go
type skiplistZSet struct {
    dict map[string]*node
    zsl  *skipList
}

type skipList struct {
    header, tail *node
    length       int
    level        int
}

type node struct {
    member   string
    score    float64
    backward *node
    levels   []level
}

type level struct {
    forward *node
    span    int
}
```

`header` 是哨兵，不计入长度。`tail` 指向最后一个成员，空表时为 nil。首个成员的 `backward` 为 nil。节点按 `(score, member)` 升序排列，同分时直接比较 Go 字符串的字节序。

### 3.5 层高与跨度

新节点从 1 层开始，每次以 1/4 的概率增加一层，最多 32 层，沿用 [Redis 的跳表参数](https://github.com/redis/redis/blob/8.12.2/src/server.h#L694-L695)。`level` 记录当前有效层数，空表保留 1 层。

`span` 表示沿当前指针前进时越过的底层成员数，包含目标节点。若 `forward` 为 nil，跨度等于当前节点之后剩余的成员数。Go 在每层显式保存跨度。Redis 复用普通节点第 0 层的跨度字段保存节点元信息，Go 省略这项内存优化。

每次写入后应满足以下条件。

- `len(dict) == zsl.length`，底层链表中每个成员恰好出现一次，且 `dict[n.member] == n`。
- 第 0 层相邻节点的前后指针相互对应，各层都遵循相同的排序规则。
- 从哨兵沿任一有效层走到 nil，累计跨度等于集合长度，包括最后一段指向 nil 的跨度。

## 4. 逻辑设计

### 4.1 新增与改分（ZADD）

命令层先校验所有分数，避免后面的非法分数导致部分写入。随后按输入顺序调用 `Add`，只累计新增成员数。`ZSet.Add` 在写入前拒绝 `NaN`，校验失败时不修改集合。下表描述跳表实现处理合法输入的方式。

| 字典查找结果 | 操作 | 新增标记 |
| --- | --- | --- |
| 成员不存在 | 随机生成层高，将新节点插入跳表，再把节点指针写入字典 | true |
| 分数未变 | 保持节点和索引不变 | false |
| 新分数严格高于前驱、低于后继，缺失的邻居忽略 | 原地更新节点分数 | false |
| 其余情况，包括与邻居同分 | 按旧分数摘下节点，更新分数，按新顺序重新插入同一节点 | false |

改分保留节点地址和层高，无需改写字典。与邻居同分时重新比较成员字节序。对应源码为 [zslUpdateScore](https://github.com/redis/redis/blob/8.12.2/src/t_zset.c#L396-L430)。

### 4.2 删除（ZREM）

`Remove` 查不到成员时返回 false。找到时先保留节点指针并移除字典项，再从跳表摘下该节点，返回 true。多成员删除按实际删除次数计数，重复指定同一成员只计一次。参见 [Redis 删除顺序](https://github.com/redis/redis/blob/8.12.2/src/t_zset.c#L1955-L1973)。

### 4.3 插入与摘除节点

从最高层向下查找，记录每层插入或摘除位置的前驱 `update[i]`。插入时同时记录从哨兵到该前驱的累计跨度 `rank[i]`。以下规则对应 [zslInsertNode 和 zslUnlinkNode](https://github.com/redis/redis/blob/8.12.2/src/t_zset.c#L265-L370)。

- 插入时，若新节点高于当前有效层数，新增层的前驱为哨兵，原跨度为插入前的集合长度。对新节点参与的每层，令 `d = rank[0] - rank[i]`，把前驱原跨度 `s` 拆为前驱到新节点的 `d + 1` 和新节点到后继的 `s - d`。其余跨过插入点的层将跨度加 1。
- 摘除时，若前驱直接指向目标节点，改为指向目标后继，新跨度为两段原跨度之和减 1。其余跨过删除点的层将跨度减 1。
- 同步维护第 0 层的反向指针、尾节点和长度，摘除后收缩空的最高层。改分时摘除和重插各执行一次，最终长度不变。

### 4.4 分数与数量（ZSCORE、ZCARD）

`Score` 通过字典找到节点并读取 `score`。`found` 区分成员不存在与分数为 0。`Len` 直接读取跳表的 `length`，与 [zsetLength](https://github.com/redis/redis/blob/8.12.2/src/t_zset.c#L1402-L1414) 的跳表分支一致。

### 4.5 排名（ZRANK）

按成员查字典，未命中时返回 `found = false`。命中后采用 [zslGetRankByNode](https://github.com/redis/redis/blob/8.12.2/src/t_zset.c#L672-L685) 的算法，从目标节点出发，每次沿当前节点的最高层前进，直到 nil。累计跨度即目标之后的成员数 `distance`。

Redis 内部排名从 1 开始，命令返回时[减去 1](https://github.com/redis/redis/blob/8.12.2/src/t_zset.c#L2046-L2064)。Go 接口直接返回 `length - distance - 1`。例如 5 个成员中，某节点之后还有 2 个成员，则其排名为 2。

### 4.6 区间查询（ZRANGE）

两种查询都先定位首个匹配节点，再沿第 0 层读取 `Entry` 副本。命令层根据 `WITHSCORES` 决定是否输出分数。

- **按排名**。负下标加上集合长度，起点最小取 0，终点最大取 `length - 1`。处理后若起点大于终点，返回空列表。从哨兵按跨度前进到内部排名 `start + 1`，读取 `stop - start + 1` 个成员。
- **按分数**。命令层将 `(90` 解析为排除 90 的下界或上界。查找时从最高层向下跳过低于下界的成员，下界开放时也跳过等于下界的成员。从下一个节点开始读取，遇到超过上界或等于开放上界的节点即停止。

## 5. 测试设计

### 5.1 功能测试

通过 `zset.New()` 创建集合，在包外测试中验证公开方法。

- 编码查询：空集合和成员增删、改分后的 `Encoding()` 均返回 `zset.EncodingSkiplist`，查询编码不改变数据。
- 新增与改分：首次添加成员时返回新增标记。再次写入同一成员时，分数和排名随之更新，成员总数不变。
- 排名与区间：按排名读取全部成员，逐一核对每个成员的排名与列表下标、分数与查询结果是否一致。同分成员按字节升序排列。
- 删除：删除成员后，按分数和排名查询的结果都不再包含该成员，后续成员的排名依次前移一位。

包内测试额外检查第 3.5 节的三项约束。构造多层节点，分别覆盖原地改分、跨节点重排和改分后与邻居同分。三种情况下字典引用的节点地址都应保持不变。删除最高层唯一节点后，检查有效层数与剩余成员排名。

### 5.2 边界测试

| 场景 | 预期结果 |
| --- | --- |
| 在空集合中查询或删除成员 | 分数和排名查询均返回不存在标记，删除返回 false，集合长度仍为 0 |
| 重复写入相同成员和分数 | 新增标记为 false，排名和成员总数不变 |
| 将已有成员的分数更新为 `NaN` | 返回错误，原分数和排名不变 |
| 对含 3 个成员的集合查询排名区间 `[-5, 5]` | 返回全部 3 个成员 |
| 查询起点大于终点的排名区间 | 返回空列表 |
| 分数上下界相等 | 两端都包含时返回所有同分成员，任一端排除时返回空列表 |
| 同一次 `ZADD` 先给出合法分数，后给出非法分数 | 整条命令失败，集合保持原状 |
| 同一次 `ZREM` 两次指定同一已有成员 | 返回 1，长度只减少 1 |
| 删除最后一个成员 | 集合长度为 0，数据库移除对应键 |
| 成员分数为 0，排名也为 0 | `Score` 和 `Rank` 的 found 均为 true |

### 5.3 对照测试

从空的 `leaderboard` 开始，依次执行下列命令。表中列出预期结果，供 Go 单元测试和 Redis 8.12.2 对照实验使用。

| 命令 | 预期结果 | 验证点 |
| --- | --- | --- |
| `ZADD leaderboard 90 Bob 90 Alice 80 Carol` | `3` | 新增三个成员 |
| `ZRANGE leaderboard 0 -1 WITHSCORES` | `Carol 80 Alice 90 Bob 90` | 同分时按成员字节排序 |
| `ZADD leaderboard 100 Carol` | `0` | 改分不增加成员数 |
| `ZSCORE leaderboard Carol` | `100` | 字典记录已更新 |
| `ZRANK leaderboard Carol` | `2` | 成员从首位移到末位 |
| `ZRANGE leaderboard -2 -1` | `Bob Carol` | 负下标与闭区间 |
| `ZRANGE leaderboard 90 90 BYSCORE` | `Alice Bob` | 分数上下界相同时返回所有同分成员 |
| `ZRANGE leaderboard (90 100 BYSCORE` | `Carol` | 排除下界 90，包含上界 100 |
| `ZREM leaderboard Alice` | `1` | 删除首位成员 |
| `ZRANK leaderboard Carol` | `1` | 删除后跨度已更新 |
| `ZSCORE leaderboard Alice` | 空值 | 字典中无残留 |
| `ZCARD leaderboard` | `2` | 两次写入 Carol 只计一个成员 |

## 6. 实现计划

每项任务只交付一个可验证的行为，**仅允许新建或修改「文件路径」列指定的一个文件**。需要改动多个文件时，先按文件拆分任务并标明直接依赖。实现代码和测试代码分属不同文件时，分别安排任务。

- Go 文件路径相对于 `repositories/mini/redis-go/types/zset/`，实验记录路径相对于仓库根目录。
- 在 `repositories/mini/redis-go` 目录运行 `go test ./types/zset`。验收通过后统一更新计划状态，避免在实现任务中同时修改本文件。
- 同一次操作涉及的指针、跨度和长度更新应在同一文件内完成，确保操作结束后满足第 3.5 节的约束。

### 6.1 跳表基础

| 编号 | 任务 | 文件路径 | 前置依赖 | 验收条件 | 状态 |
| --- | --- | --- | --- | --- | --- |
| 01 | 创建空跳表 | `skiplist.go` | 无 | 哨兵的前进指针均为 nil，尾节点为 nil，长度为 0，有效层数为 1。 | 已完成 |
| 02 | 实现节点比较 | `skiplist.go` | 无 | 先比较分数，同分时按成员字节序比较，只有两者均相同才判等。 | 已完成 |
| 03 | 生成随机层高 | `skiplist.go` | 无 | 用可控的随机输入验证每层以 1/4 的概率晋升，层高最小为 1、最大为 32。 | 已完成 |
| 04 | 查找插入位置 | `skiplist.go` | 01、02 | 在手工构造的多层跳表中，逐层核对前驱 `update[i]` 和到达前驱的累计跨度 `rank[i]`。 | 已完成 |
| 05 | 插入指定层高的节点 | `skiplist.go` | 04 | 在表头、表中和表尾插入后，顺序、双向链接和各层跨度正确，新节点可抬高有效层数。 | 已完成 |
| 06 | 摘除指定节点 | `skiplist.go` | 05 | 删除最高层唯一节点后层数收缩，摘除最后一个节点后恢复空表状态。 | 已完成 |

### 6.2 成员读写

| 编号 | 任务 | 文件路径 | 前置依赖 | 验收条件 | 状态 |
| --- | --- | --- | --- | --- | --- |
| 07 | 创建空的 `skiplistZSet` | `skiplist_zset.go` | 01 | 字典可写，跳表为空，两个实例互不影响。 | 待办 |
| 08 | 新增成员 | `skiplist_zset.go` | 03、05、07 | `Add` 返回 `true, nil`，字典指向刚插入跳表的节点。 | 待办 |
| 09 | 定义分数校验函数 | `zset.go` | 无 | 拒绝 `NaN`，允许有限分数和正负无穷。 | 待办 |
| 10 | 处理重复写入 | `skiplist_zset.go` | 08 | 同一成员再次写入相同分数时返回 `false, nil`，不创建新节点。 | 待办 |
| 11 | 原地改分 | `skiplist_zset.go` | 08 | 新分数严格位于相邻分数之间时，只更新节点分数，链接和跨度不变。 | 待办 |
| 12 | 改分后重新定位 | `skiplist_zset.go` | 06、11 | 跨过其他节点或与邻居同分时，重插原节点，保持地址、层高和成员总数不变。 | 待办 |
| 13 | 实现 `Remove` | `skiplist_zset.go` | 06、08 | 首次删除返回 true，字典和跳表均无残留，再次删除返回 false。 | 待办 |
| 14 | 实现 `Score` | `skiplist_zset.go` | 08 | 能区分成员不存在和成员分数为 0。 | 待办 |
| 15 | 实现 `Len` | `skiplist_zset.go` | 07 | 返回跳表长度，空集合返回 0。 | 待办 |

### 6.3 排名与按排名查询

| 编号 | 任务 | 文件路径 | 前置依赖 | 验收条件 | 状态 |
| --- | --- | --- | --- | --- | --- |
| 16 | 从节点计算内部排名 | `skiplist.go` | 05 | 沿各节点最高层累加到表尾的跨度，首节点的内部排名为 1，尾节点为集合长度。 | 待办 |
| 17 | 实现 `Rank` | `skiplist_zset.go` | 08、16 | 从字典定位成员并返回从 0 开始的排名，未命中时 `found` 为 false。 | 待办 |
| 18 | 按内部排名定位节点 | `skiplist.go` | 05 | 用跨度跳转，给定首位、中间位和末位排名时均返回对应节点。 | 待办 |
| 19 | 定义区间结果 `Entry` | `zset.go` | 无 | `Entry` 仅包含成员和分数，可独立于跳表节点复制。 | 待办 |
| 20 | 规范化排名区间 | `zset.go` | 无 | 集合长度为 3 时，`[-2, -1]` 转为 `[1, 2]`，`[-5, 5]` 转为 `[0, 2]`，完全越界或反向区间返回空。 | 待办 |
| 21 | 实现 `RangeByRank` | `skiplist_zset.go` | 07、18、19、20 | 从起点读取到终点并返回 `Entry` 值副本，修改返回值不影响集合。 | 待办 |

### 6.4 按分数查询

| 编号 | 任务 | 文件路径 | 前置依赖 | 验收条件 | 状态 |
| --- | --- | --- | --- | --- | --- |
| 22 | 定义 `ScoreBound` 的边界判定 | `zset.go` | 无 | 分数等于边界时，闭边界接受、开边界排除，支持正负无穷。 | 待办 |
| 23 | 定位满足下界的首个节点 | `skiplist.go` | 05、22 | 闭下界保留第一个同分成员，开下界跳过全部同分成员。 | 待办 |
| 24 | 实现 `RangeByScore` | `skiplist_zset.go` | 07、19、23 | 从首个匹配节点读取到上界，验证四种开闭组合及上下界相等、下界大于上界的情况。 | 待办 |

### 6.5 编码与公开方法

| 编号 | 任务 | 文件路径 | 前置依赖 | 验收条件 | 状态 |
| --- | --- | --- | --- | --- | --- |
| 25 | 定义 `Encoding` 及常量 | `encoding.go` | 无 | 三个常量的字符串值分别为 `listpack`、`skiplist`、`btree`。 | 待办 |
| 26 | 定义私有接口 `encoding` | `encoding.go` | 19、22、25 | 接口包含第 3.3 节的 7 个数据操作和 `kind()`。 | 待办 |
| 27 | 实现跳表编码标识 | `skiplist_zset.go` | 10、12、13、14、15、17、21、24、26 | `kind()` 返回 `EncodingSkiplist`，编译期断言 `*skiplistZSet` 满足 `encoding`。 | 待办 |
| 28 | 通过 `New() *ZSet` 创建集合 | `zset.go` | 27 | 公开结构体只持有私有字段 `enc`，每次调用均创建独立的空集合。 | 待办 |
| 29 | 实现 `(*ZSet).Encoding` | `zset.go` | 28 | 返回 `z.enc.kind()`，不暴露具体编码实例。 | 待办 |
| 30 | 实现 `(*ZSet).Add` | `zset.go` | 09、28 | 拒绝 `NaN`，合法输入交给当前实现，保留新增标记和错误。 | 待办 |
| 31 | 实现 `(*ZSet).Remove` | `zset.go` | 28 | 仅在当前实现实际删除成员时返回 true。 | 待办 |
| 32 | 实现 `(*ZSet).Score` | `zset.go` | 28 | 返回当前实现的分数和存在标记。 | 待办 |
| 33 | 实现 `(*ZSet).Len` | `zset.go` | 28 | 读取当前实现的成员数。 | 待办 |
| 34 | 实现 `(*ZSet).Rank` | `zset.go` | 28 | 返回当前实现的零起始排名和存在标记。 | 待办 |
| 35 | 实现 `(*ZSet).RangeByRank` | `zset.go` | 28 | 按给定排名区间返回当前实现的查询结果。 | 待办 |
| 36 | 实现 `(*ZSet).RangeByScore` | `zset.go` | 28 | 将上下界和开闭标记完整传递给当前实现。 | 待办 |

### 6.6 测试与对照验证

| 编号 | 任务 | 文件路径 | 前置依赖 | 验收条件 | 状态 |
| --- | --- | --- | --- | --- | --- |
| 37 | 验证跳表结构约束 | `skiplist_test.go` | 06、16、18 | 构造多层节点，插入和摘除后核对各层跨度、前后指针及排名。 | 待办 |
| 38 | 验证共享节点 | `skiplist_zset_test.go` | 27 | 改分和重排保留节点地址，删除后字典与跳表均无残留。 | 待办 |
| 39 | 验证编码查询 | `zset_test.go` | 29、30、31 | 通过公开方法检查首版空集合、增删和改分后的编码。 | 待办 |
| 40 | 验证公开方法的边界行为 | `zset_test.go` | 30、31、32、33、34、35、36 | 第 5.2 节中属于集合层的用例全部通过。 | 待办 |
| 41 | 用公开方法复现第 5.3 节的操作序列 | `zset_test.go` | 30、31、32、33、34、35、36 | 逐步断言返回值，确认改分和删除后排名与区间结果一致。 | 待办 |
| 42 | 在 Redis 8.12.2 上记录基准结果 | `projects/learn-redis/zset-results.md` | 无 | 从空集合执行第 5.3 节的 12 条命令，保存版本、配置、输入和实际响应。 | 待办 |
| 43 | 验证 redis-go 命令兼容性 | `projects/learn-redis/zset-results.md` | 41、42 | 待命令层接入后，用 `redis-cli` 从空集合执行相同命令，逐条比对响应，单独记录编码差异。 | 待办 |
