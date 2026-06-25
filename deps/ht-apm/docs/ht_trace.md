**Trace**

<a name="heading_0"></a>**调用链（JSON格式）**

**监控协议标准**
下表为服务链的消息字段。

|    **字段名**     | **字段类型** | **是否必填** |                                    **说明**                                    |
|:--------------:|:--------:|:--------:|:----------------------------------------------------------------------------:|
|    initial     | Boolean  |    是     |                               当前消息是否是服务链的起始节点                                |
|    traceId     |  String  |    是     |                            服务链中每次完整链路中唯一，推荐使用UUID                            |
|    chainId     |  String  |    是     |                              用于区分调用链中调用顺序与嵌套层次。                              |
|    protocol    |  String  |    否     |                          服务协议，dubbo、http、xstep、ami等                          |
|    appName     |  String  |    是     |                                     单元名称                                     |
|  consumerSide  | Boolean  |    是     |                         上报数据是否为consumer？否则是provider                          |
|  serviceGroup  |  String  |    否     |                               服务分组，注意符号支持-\_.                                |
|  serviceName   |  String  |    是     |            <p>服务名，注意符号支持-\_.</p><p>dubbo: 服务名称<br>http: 请求URL</p>            |
| serviceVersion |  String  |    否     |                               服务版本，注意符号支持-\_.                                |
|   methodName   |  String  |    是     |                                方法名，注意符号支持-\_.                                |
|  consumerHost  |  String  |    是     |                                 Consumer IP                                  |
|  consumerPort  | Integer  |    否     |                                Consumer Port                                 |
|  providerHost  |  String  |    是     |                                  ProviderIP                                  |
|  providerPort  | Integer  |    否     |                                Provider Port                                 |
|   startTime    |   Long   |    是     |                                请求开始时间（毫秒时间戳）                                 |
|    endTime     |   Long   |    是     |                                请求结束时间（毫秒时间戳）                                 |
|    success     | Boolean  |    是     |                                    请求是否成功                                    |
|      code      |  String  |    否     |                                    业务状态码                                     |
|      tags      |   Map    |    否     |       拓展字段，该字段可以扩展业务属性信息，如：单号、设备号、重要的请求参数和响应等信息。该信息可在apm链路分析中进行检索和展示。        |
|  messageType   |  String  |    否     | <p>SYNC/ASYNC/PUSH/MULTICAST</p><p>消息标识，区分同步调用和异步消息（包括发送和接收，如xstep、AMI等）</p> |

**消息格式**

**消息以数组的形式提供，序列化为json对象。Json对象示例如下：**

```json
[
  {
    "protocol": "dubbo",
    "providerPort": 7010,
    "consumerSide": true,
    "serviceVersion": "1.0.0",
    "endTime": 1484887076041,
    "serviceName": "cn.com.git.htsc.sproc2dubbo.service.SprocService",
    "startTime": 1484887076031,
    "appName": "zlcft_product",
    "chainId": "0",
    "consumerPort": 0,
    "initial": true,
    "serviceGroup": "",
    "traceId": "35d01fc4-7cd7-48a7-be6f-36603e5c8d62",
    "methodName": "$invoke",
    "success": true,
    "consumerHost": "192.168.71.41",
    "providerHost": "192.168.71.42",
    "code": "110001",
    "tags": {
      "tag1": "value1",
      "tag2": "value2"
    }
  }
]
```

**交互请求头协议**

|       **字段**        | **必填** |                                            **备注**                                             |
|:-------------------:|:------:|:---------------------------------------------------------------------------------------------:|
|       TraceId       |   是    |                                    服务链中每次完整链路中唯一，推荐使用UUID                                     |
|       ChainId       |   是    |                                      用于区分调用链中调用顺序与嵌套层次。                                       |
|      X-Sampled      |   是    |                                是否采样。1代表上报，0代表不上报。注意采样会影响调用量统计。                                |
|   ConsumerAppName   |   否    |                                     consumer单元名（p端数据上报使用）                                     |
|    ConsumerHost     |   否    |                                   consumer节点IP信息（p端数据上报使用）                                    |
| ConsumerServiceName |   否    |           consumer服务名，推荐使用本次调用中consumer节点作为provider暴露的服务名，可用于追踪接口级别的调用关系（p端数据上报使用）            |
| ConsumerMethodName  |   否    |                                     consumer方法名（p端数据上报使用）                                     |
|       Baggage       |   否    | 在Trace的所有调用中全局传输，可以用来存储业务数据（如customerID等）。存储数量量太大或元素太多，可能降低吞吐量、增加RPC延迟。（各信息间使用逗号隔开）（p端数据上报使用） |

<a name="heading_1"></a>**补充调用链实现细节**

- 在每次服务发起时会生成一个全局唯一的UUID作为traceID，并在链路调用过程中，traceID会传递到每个链路环节，通过这个traceID将每个孤立的调用串联起来。
- 通过调用链的深度和广度信息，获取微服务调用的时序层次信息，并且可以识别循环嵌套调用。
-

调用链路中每个链路节点都会生成一个chainID，用于区分调用链中调用顺序与嵌套层次。chainID生成规则：嵌套层级用“.”表示，调用顺序从0开始计数，首次发起调用，链路环节默认chainID为0，后面链路环节chainID为：[父链路chainID]+“.”+[子链路调用顺序]
，示例如下:

- 前端应用发起第一次调用，调用服务A，链路环节的chainID记作0，
- A第一次调用服务B，链路环节的chainID记作0.0（父链路chainID：0），
- B发起第一次调用Redis组件，链路环节的chainID记作0.0.0（父链路chainID：0.0），
- B发起第二次调用服务D，链路环节的chainID记作0.0.1（父链路chainID：0.0），
- A发第二次调用，调用服务C，链路环节chainID记作0.1（父链路chainID：0），

…

调用链式关系如下图示例：

![](ht_trace.png)


