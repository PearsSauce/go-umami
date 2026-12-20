package fxapp

import (
	"testing"

	"go.uber.org/fx"
)

// TestAllModulesFxGraphValidate 在构建期验证五域二十座全部 Fx Provide/Invoke 依赖图闭合无缺漏或循环。
func TestAllModulesFxGraphValidate(t *testing.T) {
	if err := fx.ValidateApp(AllModules); err != nil {
		t.Fatalf("fx.ValidateApp(AllModules) failed: %v", err)
	}
}
