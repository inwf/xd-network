<div align="center">
  <h1>xd-network</h1>
  <p><strong>西安电子科技大学校园网自动登录服务</strong></p>
  <p>通过网页设置账号和检测间隔，校园网认证掉线后自动重新登录。</p>
  <p>
    <a href="#快速开始"><strong>快速开始</strong></a> ·
    <a href="#设置">设置</a> ·
    <a href="#日志">日志</a>
  </p>
</div>

## 快速开始

在接入西电校园网的 Linux 服务器上部署。

### 拉取预构建镜像

将 `compose.prebuilt.yaml` 下载到部署目录，保留文件名，然后在该目录执行下面的命令。 [compose.prebuilt.yaml 文件页面](compose.prebuilt.yaml)

```bash
docker compose -f compose.prebuilt.yaml up -d --pull always
```

如果服务器无法访问 GitHub Container Registry，按 `compose.prebuilt.yaml` 中的注释将 `image` 替换为毫秒镜像地址。更新服务时再次执行同一条命令。

### 从源代码构建

克隆仓库后，使用 `compose.build.yaml` 在本地构建镜像并启动服务。

```bash
git clone https://github.com/inwf/xd-network.git
cd xd-network
docker compose -f compose.build.yaml up -d --build
```

## 设置

设置页面监听服务器的 `127.0.0.1:1124`。在服务器本机打开 `http://127.0.0.1:1124`，填写校园网账号、密码、运营商和检测间隔。

如需在自己的电脑打开页面，先在本机终端运行以下命令，再用浏览器打开同一地址。

```bash
ssh -N -L 1124:127.0.0.1:1124 用户名@服务器地址
```

## 日志

运行日志保存在 `data/`，保留最近七天。在 Compose 文件所在目录查看当天日志。

```bash
tail -F "data/xd-network-$(TZ=Asia/Shanghai date +%F).log"
```

<p align="center"><sub>如果 xd-network 对你有所帮助，欢迎在 <a href="https://github.com/inwf/xd-network">GitHub</a> 上点亮 Star，让更多人发现它。</sub></p>
