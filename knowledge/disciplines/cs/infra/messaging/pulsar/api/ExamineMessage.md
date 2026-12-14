---
color: "#5B6CDA"
---

# examineMessage()

`examineMessage()` 按相对位置查看持久化 Topic 中保留的消息。查询无需指定订阅，不会确认消息或推进订阅的消费游标。

## 1. 定位消息

```http
GET /admin/v2/persistent/{tenant}/{namespace}/{topic}/examinemessage
```

分区 Topic 必须指定具体分区，例如 `orders-partition-0`。直接查询分区 Topic 的根名称会返回 HTTP 405。

| 查询参数 | 默认值 | 含义 |
| --- | --- | --- |
| `initialPosition` | `latest` | `earliest` 从最早保留的 entry 向后数，`latest` 从最新的 entry 向前数。 |
| `messagePosition` | `1` | 目标 entry 的序号，从 1 开始。每次查询一个位置。 |

假设当前保留的 entry 按写入顺序为 A、B、C、D、E。指定 `messagePosition=2` 时，`earliest` 选中 B，`latest` 选中 D。

## 2. 查询示例

查看 `orders` 的分区 0 中最新的 entry。响应头包含消息元数据，响应体是二进制消息数据。

```bash
curl -i -L 'http://localhost:8080/admin/v2/persistent/public/default/orders-partition-0/examinemessage?initialPosition=latest&messagePosition=1'
```

使用 Java Admin API 查询同一位置。

```java
Message<byte[]> message = admin.topics().examineMessage(
    "persistent://public/default/orders-partition-0", "latest", 1);
```

## 3. 批量发送对结果的影响

Broker 按 ManagedLedger 的 entry 计数。开启批量发送后，一个 entry 可以包含多条业务消息。Java Admin 客户端解析该 entry 后，只返回其中的第一条消息。

例如，最新的 entry 包含按顺序写入的 M1、M2、M3。调用 `examineMessage(topic, "latest", 1)` 会得到 M1。将序号改为 2 会定位到前一个 entry，无法用这个参数选取同一批次中的 M2 或 M3。
