# xd-network

西安电子科技大学校园网自动登录与断线重连服务。服务运行在 Linux 服务器的 Docker 容器中，自行检测校园网状态并在认证掉线后重新登录。

## 部署

服务器需要接入西电校园网，并安装 Docker Engine 和 Docker Compose。

```bash
git clone git@github.com:inwf/xd-network.git
cd xd-network
docker compose up -d --build
```

## 设置

设置页面监听服务器的 `127.0.0.1:8765`。在服务器本机打开 `http://127.0.0.1:8765`，填写校园网账号、密码、运营商和检测间隔。

如需在自己的电脑打开页面，可以使用 SSH 转发：

```bash
ssh -N -L 8765:127.0.0.1:8765 用户名@服务器地址
```

转发只用于访问设置页面。网络检测和校园网登录由服务器自行完成。

## 数据与日志

账号设置保存在 `data/config.db`，密码以 AES-256-GCM 加密。密钥保存在 Docker 命名数据卷中。迁移或备份时需要同时保留数据库和密钥数据卷。

日志保存在 `data/`，只保留最近七天。使用 `docker compose logs -f` 查看容器运行记录。

<p align="center">如果 xd-network 帮你更方便地保持校园网连接，欢迎在 <a href="https://github.com/inwf/xd-network">GitHub 上点亮 Star</a>，让更多人发现它。</p>
