# xd-network

西安电子科技大学校园网自动登录服务。定时检测网络，校园网认证掉线后自动重新登录。

## 部署

在接入西电校园网的服务器上执行以下命令。

```bash
git clone https://github.com/inwf/xd-network.git
cd xd-network
docker compose up -d --build
```

## 设置

设置页面监听服务器的 `127.0.0.1:8765`。在服务器本机打开 `http://127.0.0.1:8765`，填写校园网账号、密码、运营商和检测间隔。

如需在自己的电脑打开页面，先在本机终端运行以下命令，再用浏览器打开同一地址。

```bash
ssh -N -L 8765:127.0.0.1:8765 用户名@服务器地址
```

## 日志

运行日志保存在 `data/`，保留最近七天。在项目目录查看当天日志。

```bash
tail -F "data/xd-network-$(TZ=Asia/Shanghai date +%F).log"
```

<p align="center">如果 xd-network 帮你更方便地保持校园网连接，欢迎在 <a href="https://github.com/inwf/xd-network">GitHub 上点亮 Star</a>，让更多人发现它。</p>
