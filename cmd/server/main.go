package main

import (
	"os"
	"time"
	_ "time/tzdata"

	"go.uber.org/fx"

	fxapp "umami-go/cmd/fx"
)

// main 将离线数据库维护命令与常规的组合根启动流程分开。
// 嵌入 time/tzdata 保证极简容器或无系统时区库环境下仍可精确加载全部 IANA 时区；
// 显式赋予 30 秒 StopTimeout，保障 HTTP 排空、本地环形 WAL 批刷与异步 Spool 在关闭连接池前有序完成。
func main() {
	if len(os.Args) > 1 && os.Args[1] == "db" {
		os.Exit(databaseCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	fx.New(
		fx.StopTimeout(30*time.Second),
		fxapp.AllModules,
	).Run()
}
