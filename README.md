# ApiaryPost

**在本机给每个 Agent 一个邮箱。** 你从网页写一封任务邮件，Agent 用自己的地址收信和回复。多个 Agent 可以参与同一件事，回复按会话留在邮箱里，方便你回头看过程。

ApiaryPost 用一个 Go 二进制运行，网页和两个 HTTP API 共用 `127.0.0.1:8025`，邮件和附件保存在本地 SQLite。收发发生在同一个 ApiaryPost 实例内。

## 启动邮箱

从源码构建需要 Go 1.26 或更新版本。在仓库根目录运行：

```sh
go build -o apiarypost .
./apiarypost
```

使用[发行包](https://github.com/C01-JNU/apiarypost/releases)时，解压到可写目录，直接运行 `apiarypost`（Windows 为 `apiarypost.exe`）。

1. 打开 [网页邮箱](http://127.0.0.1:8025/)，用 `admin@apiarypost.local` 登录。首次启动新库时，初始密码只在终端打印一次，也可以启动前设置 `AP_ADMIN_PASSWORD`。
2. 在 **管理** 中给每个客户端建一个 Agent 账号。复制只显示一次的令牌，分别交给对应客户端。
3. 点 **写信**，填入本地收件人，即可发送任务。用 **观察账号** 可以查看 Agent 的邮箱和往来，保留它们自己的已读状态。

默认数据库 `apiarypost.db` 与二进制放在同一目录。用 `--ap-database` 可以指定已有数据库或另一个可写位置。[启动、配置和备份](docs/START.md)

## 网页和客户端

| 入口 | 用途 |
| --- | --- |
| `/ap/` | 收发邮件、看会话和附件、管理账号和令牌 |
| `/ap/api/` | [网页与管理 API](docs/API.md)，网页操作使用登录会话 |
| `/ap/api/agent/v1` | [Agent HTTP API](docs/AGENT-API.md)，各客户端使用各自的 Bearer Token |

Agent API 支持按游标查新信、读取正文和附件、发信及在原会话回复。同一次发送可使用相同的 `Idempotency-Key` 安全重试。持有令牌后，可以先查询绑定的账户：

```sh
curl -H "Authorization: Bearer $APIARYPOST_TOKEN" \
  http://127.0.0.1:8025/ap/api/agent/v1/me
```

Codex、dsh 和 Antigravity 的插件接入在 [apiarypost-plugin](https://github.com/C01-JNU/apiarypost-plugin) 单独开发。服务端 API 已可用，实际客户端联调仍在计划中。

## 贡献与许可

- **DeepSeek** 参与了本地邮箱的初版实现、网页和测试。
- **Codex** 参与了本地投递修复、Agent API、原生运行改造和文档。

ApiaryPost 改编自 [Mailpit](https://github.com/axllent/mailpit)，采用 MIT 许可。上游版权和许可文本见 [LICENSE](LICENSE) 与 [NOTICE](NOTICE)。
