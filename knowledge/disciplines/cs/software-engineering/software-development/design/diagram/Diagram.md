# 技术设计图

根据要回答的问题选择设计图。同一份设计可以用结构图交代系统组成，再用时序图或状态机图展开关键场景。

## 1. 常用设计图

| 图 | 回答的问题 | 适合放置的章节 | 订单系统示例 |
| --- | --- | --- | --- |
| 系统上下文图 | 谁使用系统？系统和哪些外部系统交互？ | 架构设计的「总体架构」，随系统边界一起介绍。 | 买家使用订单系统，订单系统向外部支付渠道发起支付。 |
| 容器图（C4） | 系统内部有哪些应用和数据存储，它们如何连接？ | 架构设计的「总体架构」，作为主要结构图。 | 展示 Web 应用、订单 API、异步处理服务和订单数据库。 |
| 组件图（C4） | 一个应用内部有哪些组件，各自负责什么？ | 架构设计的「逻辑架构」或服务设计的「内部架构」。 | 展示订单 API 的请求处理、订单编排和数据访问组件。 |
| 依赖关系图 | 哪个单元依赖哪个单元，依赖什么能力？ | 架构设计的「逻辑架构」、服务设计的「外部依赖」或模块设计的「依赖关系」。 | 订单服务依赖库存服务提供的库存预占接口。 |
| 时序图 | 一次交互中，各参与方按什么顺序调用或发消息？ | 架构设计的「运行架构」、服务设计的「核心流程」或功能设计文档的「服务与模块交互」。 | 创建订单时，先预占库存，再发起支付，随后接收支付事件。 |
| 流程图 | 流程有哪些步骤和分支？ | 功能设计文档的「功能流程与业务规则」，或服务设计的「核心流程」。 | 库存不足时终止下单，预占成功后进入支付。 |
| 状态机图 | 对象有哪些状态，什么事件允许状态转换？ | 功能设计文档的「状态流转」，或模块设计的「状态管理」。 | 订单在收到支付成功事件后从待支付转为已支付。 |
| 实体关系图（ER 图） | 数据实体如何关联，关联的基数是什么？ | 架构设计的「数据架构」或服务设计的「数据设计」。 | 一笔订单包含多条订单明细。 |
| 数据流图 | 数据从哪里来，经过什么处理，最终流到哪里？ | 架构设计的「数据架构」或服务设计的「数据设计」。 | 支付事件流向订单服务和对账系统，各自使用所需字段。 |
| 部署拓扑图 | 实例部署在哪里，网络与故障隔离边界是什么？ | 架构设计的「部署架构」或服务设计的「部署与运行」。 | 订单服务的实例分布在多个可用区，应用和数据库位于不同子网。 |

「总体架构图」用于展示总体结构，可以用 C4 容器图表达。容器图里的容器指应用或数据存储，Docker 容器、Kubernetes Pod 和节点的实际部署位置可用部署拓扑图表达。

## 2. 依赖关系的标注

在图例里约定箭头方向。例如，采用「依赖方 → 被依赖方」时，`订单服务 → 库存服务` 表示订单服务依赖库存服务。在线上注明依赖类型或能力，例如「RPC 调用库存预占接口」「订阅支付结果事件」或「导入订单状态模块」。查看一次请求的先后顺序时，可以用时序图补充。

## 3. 图例：电商订单系统

以下示例采用同一个下单场景。系统上下文图、容器图和组件图依次展开系统、系统内的应用和应用内部的组件。

### 3.1 系统上下文图

展示订单系统的使用者和外部依赖。库存服务和支付渠道在这个示例中位于订单系统边界之外。

```mermaid
flowchart LR
    Buyer["买家"] -->|下单和查询订单| Orders["订单系统"]
    Orders -->|预占库存| Inventory["库存服务"]
    Orders -->|发起支付| Provider["支付渠道"]
    Provider -->|通知支付结果| Orders
```

### 3.2 容器图（C4）

展开订单系统，展示应用和数据存储。连线说明调用协议或交互方式。

```mermaid
flowchart LR
    Buyer["买家"]
    Inventory["库存服务"]
    Provider["支付渠道"]
    subgraph Boundary["订单系统"]
        Web["Web 应用"]
        API["订单 API"]
        Worker["支付事件处理器"]
        Broker["消息队列"]
        Store[("订单数据库")]
    end
    Buyer -->|使用浏览器| Web
    Web -->|HTTPS| API
    API -->|RPC 预占库存| Inventory
    API -->|HTTPS 发起支付| Provider
    Provider -->|HTTPS 通知支付结果| API
    API -->|发布支付结果事件| Broker
    Broker -->|传递支付结果事件| Worker
    API -->|读写订单| Store
    Worker -->|更新订单状态| Store
```

### 3.3 组件图（C4）

展开容器图中的订单 API，展示几个主要组件的职责和调用关系。

```mermaid
flowchart LR
    Web["Web 应用"]
    Store[("订单数据库")]
    subgraph API["订单 API"]
        Handler["下单处理组件"]
        Workflow["订单编排组件"]
        Repository["订单数据访问组件"]
    end
    Web -->|提交下单请求| Handler
    Handler -->|执行创建订单| Workflow
    Workflow -->|保存订单| Repository
    Repository -->|读写订单| Store
```

### 3.4 依赖关系图

只展开下单所需的模块依赖。箭头从依赖方指向被依赖方。

```mermaid
flowchart LR
    Checkout["下单模块"] -->|校验状态转换| State["订单状态模块"]
    Checkout -->|预占库存| InventoryClient["库存客户端"]
    Checkout -->|保存订单| Repository["订单数据访问模块"]
    InventoryClient -->|调用预占接口| Inventory["库存服务"]
```

### 3.5 时序图

展示库存预占成功后，订单如何等待并接收支付结果。

```mermaid
sequenceDiagram
    actor Buyer as 买家
    participant API as 订单 API
    participant Inventory as 库存服务
    participant Provider as 支付渠道
    participant Broker as 消息队列
    participant Worker as 支付事件处理器
    Buyer->>API: 创建订单
    API->>Inventory: 预占库存
    Inventory-->>API: 预占成功
    API->>Provider: 创建支付单
    Provider-->>API: 返回支付链接
    API-->>Buyer: 返回订单号和支付链接
    Buyer->>Provider: 完成支付
    Provider->>API: 通知支付成功
    API->>Broker: 发布支付成功事件
    Broker-->>Worker: 投递支付成功事件
    Note over Worker: 更新订单为已支付
```

### 3.6 流程图

展示下单时「库存是否充足」这个分支及其结果。

```mermaid
flowchart TD
    Start(["提交订单"]) --> Reserve["尝试预占库存"]
    Reserve --> Available{"预占成功？"}
    Available -->|否| Rejected(["返回库存不足"])
    Available -->|是| Pending["创建待支付订单"]
    Pending --> Link(["返回支付链接"])
```

### 3.7 状态机图

只关注订单的状态。待支付订单只有在确认支付单已关闭后，才走示例中的取消路径。

```mermaid
stateDiagram-v2
    state "待支付" as Pending
    state "已支付" as Paid
    state "已取消" as Cancelled
    [*] --> Pending
    Pending --> Paid : 收到支付成功结果
    Pending --> Cancelled : 确认支付单已关闭
    Paid --> [*]
    Cancelled --> [*]
```

### 3.8 实体关系图（ER 图）

一笔订单包含一条或多条订单明细，可以对应零次或多次支付尝试。

```mermaid
erDiagram
    ORDER ||--|{ ORDER_LINE : contains
    ORDER ||--o{ PAYMENT_ATTEMPT : has
    ORDER {
        string order_id PK
        string status
    }
    ORDER_LINE {
        string line_id PK
        string order_id FK
        string product_id
        int quantity
    }
    PAYMENT_ATTEMPT {
        string attempt_id PK
        string order_id FK
        string status
    }
```

### 3.9 数据流图

线上的文字是流转的数据，例如支付回执或对账结果。图中同时标出处理步骤和存储位置。

```mermaid
flowchart LR
    Provider["支付渠道"] -->|支付回执：支付单号、金额、支付状态| Normalize("校验并转换回执")
    Normalize -->|标准支付事件| Broker[("支付事件队列")]
    Broker -->|订单号、支付状态| Apply("更新订单状态")
    Apply -->|订单状态及更新时间| Orders[("订单数据库")]
    Broker -->|支付单号、金额| Reconcile("核对支付记录")
    Provider -->|结算账单| Reconcile
    Reconcile -->|差异明细| Report[("对账记录")]
```

### 3.10 部署拓扑图

展示同一个订单 API 如何部署到两个可用区，以及应用子网与数据子网的关系。

```mermaid
flowchart TD
    LB["负载均衡"]
    subgraph ZoneA["可用区 A"]
        subgraph AppA["应用子网 A"]
            APIA["订单 API 实例 A"]
        end
    end
    subgraph ZoneB["可用区 B"]
        subgraph AppB["应用子网 B"]
            APIB["订单 API 实例 B"]
        end
    end
    subgraph Data["数据子网"]
        DB[("托管订单数据库")]
    end
    LB --> APIA
    LB --> APIB
    APIA -->|私网连接| DB
    APIB -->|私网连接| DB
```
