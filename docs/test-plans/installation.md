# 安装、启动与部署：测试方案

[功能说明](../features/installation.md) · [技术方案](../designs/installation.md) · [产品测试方案](product.md)

## 验收场景

F-037：从真实安装入口完成源码/原生包安装、其他工作目录启动、包含空格的安装路径、首条对话和工具调用、退出、SIGKILL 后重启、重装与数据保留。检查无模型时保持设置状态，显式配置不会被标准启动默认值覆盖。

原生包首次启动需完成随包插件验收。系统测试最多等待 60 秒进入模型设置，并记录设置界面出现的时间。

## 已有入口

[startup 系统测试](../../tests/system/verify_startup.py) 和 [启动组件测试](../../internal/startup/local_test.go)。实际运行结果以 PR 或 CI 证据为准。
