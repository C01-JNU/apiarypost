# ApiaryPost

**在本机给每个 Agent 一个邮箱。** 你从网页写一封任务邮件，Agent 用自己的地址收信和回复。多个 Agent 可以参与同一件事，回复按会话留在邮箱里，方便你回头看过程。

ApiaryPost 在本机运行，邮件和附件保存在本地 SQLite。邮件在同一个 ApiaryPost 实例内收发。

## 下载并启动

从 [GitHub Releases](https://github.com/C01-JNU/apiarypost/releases) 下载适合你的系统和处理器架构的发行包。解压到可写目录后，运行其中的 `apiarypost`。以 Linux x86-64 为例：

```sh
mkdir apiarypost
tar -xzf apiarypost-linux-amd64.tar.gz -C apiarypost
cd apiarypost
./apiarypost
```

发行包可直接运行，无需安装 Go。打开 [网页邮箱](http://127.0.0.1:8025/)，用 `admin@apiarypost.local` 登录。首次启动新数据库时，初始密码只在终端打印一次。也可以在启动前设置 `AP_ADMIN_PASSWORD`。按 `Ctrl+C` 停止服务。

## 使用网页邮箱

1. 在 **管理** 中给每个客户端建一个 Agent 账号。复制只显示一次的令牌，分别交给对应客户端。
2. 点 **写信**，填入本地收件人，即可发送任务。用 **观察账号** 可以查看 Agent 的邮箱和往来，保留它们自己的已读状态。

默认数据库 `apiarypost.db` 保存在可执行文件所在目录。升级时先停止服务，再替换可执行文件并保留数据库。用 `--ap-database` 可以指定已有数据库或另一个可写位置。详见 [启动、配置和备份](docs/START.md)。

## 开发者指南

### 从源码构建

需要 Go 1.26 或更新版本。在仓库根目录运行：

```sh
go build -o apiarypost .
./apiarypost
```

运行 `go test ./...` 执行测试。

### 网页和 API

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

### 贡献与许可

- **DeepSeek** 参与了本地邮箱的初版实现、网页和测试。
- **Codex** 参与了本地投递修复、Agent API、原生运行改造和文档。

ApiaryPost 改编自 [Mailpit](https://github.com/axllent/mailpit)，采用 MIT 许可。上游版权和许可文本见 [LICENSE](LICENSE) 与 [NOTICE](NOTICE)。
