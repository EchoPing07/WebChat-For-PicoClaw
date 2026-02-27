# 🦞 WebChat for PicoClaw

基于 Go 的 PicoClaw 网页聊天界面

## ✨ 特性

- 单二进制文件部署
- 实时流式响应
- 工具调用可视化
- 支持 Markdown 渲染

## 🚀 快速开始

```bash
# 编译
go build -o webchat-for-picoclaw

# 运行
./webchat-for-picoclaw
```

浏览器访问 `http://localhost:9090`

## 📦 配置

```bash
./webchat-for-picoclaw -h

# 参数
-port int      Web UI 端口 (默认 9090)
-host string   监听地址 (默认 "0.0.0.0")
-bin string    PicoClaw 二进制路径 (默认 "/root/bin/picoclaw")
-session string 会话文件路径
```

## 🛠️ 技术栈

- **后端**: Go 1.21+
- **前端**: 原生 HTML/CSS/JavaScript
- **通信**: Server-Sent Events

## 💡 致谢

本项目 UI 设计灵感来自 [claw-ui](https://github.com/mohfer/claw-ui)，感谢作者的出色设计

## 📄 许可证

MIT License
