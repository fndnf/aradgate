# PvfForge × AradGate 官方落地页

纯静态、零构建依赖的联合落地页，涵盖 [PvfForge](https://github.com/fndnf/pvfforge) 与 [AradGate](https://github.com/fndnf/aradgate) 的双核全链路工作流、新一代 AI Agent 协同能力、真实桌面界面预览、AradGate 交互式运维台演示与快速上手指南。

## 目录结构

```text
landing/
├── index.html          # 主页面
├── styles.css          # DNF 风格（深渊史诗光柱 × 装备词条套装 × 技能快捷栏）响应式样式
├── app.js              # 交互脚本（双端首屏切换、截图画廊与灯箱、控制台演示、一键复制）
├── favicon.svg         # 矢量站点图标
└── assets/
    ├── hero-epic-gate.jpg  # 原创暗金深渊拱门与史诗光柱主视觉背景
    ├── pvfforge/           # PvfForge 真实桌面端高清截图（5 张）
    └── showcase/           # 端到端 AI 改档实战实机验收截图（5 张）
```

## 本地预览

无需安装 Node.js 或任何打包器，任选以下方式即可预览：

```bash
# 方式 1：Python 内置静态服务
python3 -m http.server 8090 --directory landing

# 方式 2：直接用浏览器打开
open landing/index.html
```

## 部署方式

本目录可直接发布至任意静态托管平台，无需编译步骤：

- **GitHub Pages**：将 `landing/` 内容推送到 `fndnf.github.io` 仓库根目录或开启 Pages 指向该目录。
- **Cloudflare Pages / Vercel / Netlify**：直接将发布目录设为 `landing`，构建命令留空。
- **Caddy / Nginx**：直接将 `root` 指向 `landing/` 目录即可提供静态服务。
