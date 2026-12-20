package main

import (
	"time"
	_ "time/tzdata"

	"go.uber.org/fx"

	fxapp "umami-go/cmd/fx"
)

// main 仅负责启动组合根与等待优雅停机信号（规范 §1.1）。
// 嵌入 time/tzdata 保证极简容器或无系统时区库环境下仍可精确加载全部 IANA 时区；
// 显式赋予 30 秒 StopTimeout，保障 HTTP 排空、本地环形 WAL 批刷与异步 Spool 在关闭连接池前有序完成。
func main() {
	fx.New(
		fx.StopTimeout(30*time.Second),
		fxapp.AllModules,
	).Run()
}
