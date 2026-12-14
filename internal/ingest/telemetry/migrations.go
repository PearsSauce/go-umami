package telemetry

import "embed"

//go:embed infrastructure/repository/migrations/*.sql
var Migrations embed.FS
