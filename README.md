<div align="center">
  <h1>xd-network</h1>
  <p><strong>西安电子科技大学校园网自动登录服务</strong></p>
  <p>通过网页或终端设置账号，校园网认证掉线后自动重新登录。</p>
  <p>
    <a href="#快速开始"><strong>快速开始</strong></a> ·
    <a href="#设置">设置</a> ·
    <a href="#日志">日志</a>
  </p>
  <p>
    <a href="assets/settings-preview.webp">
      <img src="assets/settings-preview.webp" width="800" alt="校园网自动登录设置页面，展示运营商、检测间隔、每日暂停时段和运行状态">
    </a>
  </p>
</div>

## 快速开始

在接入西电校园网的 Linux 服务器上部署。

### 拉取预构建镜像

将 `compose.prebuilt.yml` 下载到部署目录，保留文件名，然后在该目录执行下面的命令。 [compose.prebuilt.yml 文件页面](compose.prebuilt.yml)

```bash
docker compose -f compose.prebuilt.yml up -d --pull always
```

如果服务器无法访问 GitHub Container Registry，按 `compose.prebuilt.yml` 中的注释将 `image` 替换为毫秒镜像地址。更新服务时再次执行同一条命令。

### 从源代码构建

克隆仓库后，使用 `compose.build.yml` 在本地构建镜像并启动服务。

```bash
git clone https://github.com/inwf/xd-network.git
cd xd-network
docker compose -f compose.build.yml up -d --build
```

## 设置

### 通过 SSH 终端设置账号

启动服务后，通过 SSH 登录服务器。执行 `docker ps` 查看容器名称，将第二条命令中的 `容器名称` 替换为实际名称。

```bash
docker ps --format 'table {{.Names}}\t{{.Image}}'
docker exec -it 容器名称 /xd-network login
```

依次输入校园网账号和密码，再输入运营商编号并按回车。输入密码时终端不显示字符。

- `1` 校园网
- `2` 中国电信
- `3` 中国联通
- `4` 中国移动

命令会保存账号、密码和所选运营商，将检测间隔设为 60 秒并关闭定时暂停。服务随即开始检测，确认离线且允许重试时提交登录。

### 通过 SSH 终端查看账号和修改检测间隔

```bash
docker exec 容器名称 /xd-network info
docker exec 容器名称 /xd-network set-interval 120
```

`info` 显示当前校园网账号、运营商和检测间隔。`set-interval` 接受 5 至 86400 之间的整数，单位为秒。修改后立即生效，重启后继续使用。暂停检测时段在网页设置。

### 通过网页设置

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

## 许可证

本项目采用 [MITNC-1.0（MIT + NO CLAUDE）](LICENSE) 许可证，授权范围和针对 Anthropic, PBC 及协议定义的关联方的限制见协议全文。

第三方资源适用各自的许可证：

- Geist 字体：[SIL Open Font License 1.1](src/assets/Geist-OFL.txt)。
- Reicon 图标：[MIT License](src/assets/Reicon-LICENSE.txt)。

<p align="center"><sub>如果 xd-network 对你有所帮助，欢迎在 <a href="https://github.com/inwf/xd-network">GitHub</a> 上点亮 Star，让更多人发现它。</sub></p>
