# 在 Mac 上玩（CrossOver）

0725 客户端没有 Mac 版，但可以通过 [CrossOver](https://www.codeweavers.com/crossover)（基于 Wine 的商业软件）运行。AradGate 的 `ijl15.dll` 内置了所需的兼容处理，玩家不用另外打补丁。

> 目前只在一台机器上实测过：Apple 芯片（M3 Pro）、macOS 26.7、CrossOver 26.3。范围见[第 5 节](#5-测试范围)。

## 1. 准备

**服主**：在「登录器打包」中生成 **Windows x64** 包，并注意两点：

- **必须填写「游戏服地址（`game_host`）」**。留空时，Winsock 的兼容处理不会生效，游戏会弹出“請透過Garena+執行”。
- 使用包含本页所述兼容处理的 AradGate 版本。之前生成的登录器包需要重新生成并分发。

**玩家**：

- 装好 CrossOver，并确认 Mac 能访问网关和游戏服。
- 准备一份完整的 0725 客户端，AradGate 不提供。`DNF.exe` 建议用[兼容性表](./client-compatibility.md#2-已比对的版本)中的候选版本 `ffda02ab…`。表中的 `4b4b7c62…` 在测试机上启动后崩溃在 `TerSafe.dll`，原因未查清。

## 2. 安装

1. 在 CrossOver 中新建一个容器（Bottle），类型选 **Windows 10 64 位**，例如命名为 `dnf`。图形后端保持默认的 **Auto**，不需要安装其他组件。
2. 把登录器 ZIP 解压到客户端根目录，让登录器和 `DNF.exe` 在同一层。
3. 选中该容器，用「运行命令（Run Command）」选择登录器 EXE 并运行。

之后照常登录、选频道即可。

### 可选：双击启动

新建文本文件 `启动登录器.command`，把下面三个变量改成自己的：

```bash
#!/bin/bash
BOTTLE="dnf"
CLIENT_DIR="$HOME/Games/DNF"
LAUNCHER="aradgate-launcher.exe"

exec /Applications/CrossOver.app/Contents/SharedSupport/CrossOver/bin/cxstart \
  --bottle "$BOTTLE" --no-gui --workdir "$CLIENT_DIR" -- "$CLIENT_DIR/$LAUNCHER"
```

在终端执行一次 `chmod +x 启动登录器.command`，以后双击即可。

## 3. 使用时注意

- 启动时左上角可能闪过一个 Wine 菜单，它会自动关闭。**不要点其中的 “Exit desktop”**，它会退出容器里的所有程序。
- **不要强制结束登录器或 `wineserver`**，游戏可能停在最后一帧。正常关闭登录器不影响游戏。
- 打怪时把 Mac 输入法切到英文（ABC），避免技能键被输入法接走；聊天时再切回中文。

## 4. 常见问题

| 现象 | 处理 |
|---|---|
| 弹出“請透過Garena+執行” | 确认打包时填写了 `game_host`，并且登录器包含兼容处理 |
| 启动后卡住，左上角有菜单 | 登录器包过旧，重新生成并解压 |
| 主画面被压扁到左侧 | 登录器包过旧，重新生成并解压 |
| 主画面全黑，只有部分界面 | 图形后端改回 Auto。测试时 DXVK 会出现这个问题 |
| 启动后直接闪退 | 核对 `DNF.exe` 的 SHA-256，换用候选版本 |
| 画面停住，没有响应 | 强制退出游戏，再重新打开登录器 |

只替换 `ijl15.dll` 不会生效：登录器每次启动游戏前，都会用 `aradgate/assist_x86.dll` 覆盖它。`ijl15_orig.dll` 是客户端原有的文件，不要删除或替换。

## 5. 测试范围

**已通过**：

- 登录、选频道、选角色、进城、切换地图
- 进入副本，普攻、技能和伤害数字正常，能返回城镇（没有打通关）
- 鼠标、方向键、背包、世界地图、聊天侧栏
- 聊天框输入英文；中文只用程序模拟输入法提交测过
- 游戏运行时再次打开、正常关闭登录器

**未测试**：

- 重新设计界面后的登录器（以上测试用的是改版前的登录器）
- 用键盘输入拼音并选词、实际声音、全屏、帧率、长时间运行
- 内辅功能、PVF 加密、热更新
- Intel 芯片的 Mac、其他版本的 CrossOver、免费版 Wine

## 6. 兼容处理的原理

| 问题 | 原因 | 处理 | 源码 |
|---|---|---|---|
| “請透過Garena+執行” | 游戏查询服务器地址时没有生效的 `WSAStartup()`，在 Wine 中查询会失败 | 查询前多调用一次 `WSAStartup()` | [`host_redirect.c`](../client/assist/src/host_redirect.c) |
| 启动时卡住 | 游戏让任务栏最小化所有窗口，Wine 却打开开始菜单，并等它关闭 | 启动后 60 秒内自动关闭该菜单 | [`wine_compat.c`](../client/assist/src/wine_compat.c) |
| 主画面被压扁 | 游戏用同一个 D3D9 设备绘制主窗口和聊天侧栏，Wine 用错了窗口尺寸 | 每次 `Present` 都传入正确的目标区域 | [`wine_present.c`](../client/assist/src/wine_present.c) |

后两项只在检测到 Wine 时启用。第一项在设置了 `game_host` 时启用，在 Windows 上也会执行。
