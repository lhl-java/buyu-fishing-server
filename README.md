# `buyu-fishing-server` · 《灵海仙渔》完全独立多人捕鱼战斗服

本仓库是**完全独立的捕鱼战斗服与选场匹配服务**，**零代码依赖 `xuanming-server-mmo` 的 `battle` / `scene` 节点及 22 个 C++ 第三方子模块**，可独立编译、独立部署与水平扩容。

## 与上游 `buyu-server`（`xuanming-server-mmo` Fork）的解耦关系

- **`buyu-server`**：保持纯净上游底座（账号登录、选服、好友、组队、仙盟、邮件、排行、支付、防沉迷、主账本），合并上游 Bug 修复 **0 冲突**。
- **`buyu-fishing-server`（本仓）**：专责 4 人实时同屏渔桌、鱼潮生成、开炮与碰撞捕获权威结算、Boss 共斗血池与 6 大仙法；通过 `internal/platform.Bridge` 接口（默认内存账本，生产通过 `-platform-url` 接 `buyu-server` 账本 HTTP 接口）完成筹码加载与离桌幂等结算。

## 全 5 端互联支持

- **PC / Android / iOS**：原生 TCP `:19100`（Muduo 线协议 + Protobuf）或 WebSocket `:19101/ws`
- **WebGL / 微信小游戏**：二进制 WebSocket `:19101/ws`（生产配 `-ws-tls` 经 Nginx/LB 暴露 `wss://`）与 CORS HTTP 接口 `:8081`
- 同一张 4 人桌内，PC、Android、iOS、WebGL、微信小游戏玩家**实时跨端同屏联机**。

## 本地运行与测试

```powershell
go test -v ./...
go run ./cmd/buyu_fishing
```
