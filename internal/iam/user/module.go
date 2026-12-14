package user

import "go.uber.org/fx"

// Module 暴露 iam.user 座装配入口；座内仅本文件允许出现 fx. 标记（规范 §2.3）。
var Module = fx.Module("iam.user")
