package main

import (
	"go.uber.org/fx"

	fxapp "umami-go/cmd/fx"
)

// main 仅负责启动组合根与等待优雅停机信号（规范 §1.1）。
func main() {
	fx.New(fxapp.AllModules).Run()
}
