package database

import "testing"

func TestUpgradeReportStatusAndWriteBlocker(t *testing.T) {
	const extension = "2.32.3"
	for _, tc := range []struct {
		name              string
		report            UpgradeReport
		status            string
		ready, canMigrate bool
	}{
		{"current", UpgradeReport{TimescaleVersion: extension}, UpgradeReady, true, true},
		{"plain", UpgradeReport{}, UpgradeDegraded, true, true},
		{"pending repair", UpgradeReport{TimescaleVersion: extension, Tables: []UpgradeTable{{Action: "convert"}}}, UpgradeDegraded, false, true},
		{"restricted role", UpgradeReport{TimescaleVersion: extension, Tables: []UpgradeTable{{Action: "convert", RepairProblem: "requires ownership"}}}, UpgradeDegraded, false, true},
		{"schema pending", UpgradeReport{Pending: []string{"next"}}, UpgradeBlocked, false, true},
		{"bad table with pending migration", UpgradeReport{Pending: []string{"next"}, Tables: []UpgradeTable{{Problem: "missing primary key"}}}, UpgradeBlocked, false, false},
		{"bad table", UpgradeReport{Tables: []UpgradeTable{{Problem: "missing primary key"}}}, UpgradeBlocked, false, false},
		{"read only", UpgradeReport{ReadOnly: true}, UpgradeBlocked, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.report
			r.assess()
			if r.Status != tc.status || r.Ready != tc.ready || (r.Warning() != "") != (tc.status == UpgradeDegraded) {
				t.Fatalf("assessment=%+v, warning=%q", r, r.Warning())
			}
			if (r.writeBlocker(false) == nil) != (tc.status != UpgradeBlocked) || (r.writeBlocker(true) == nil) != tc.canMigrate {
				t.Fatalf("write policy mismatch for %+v", r)
			}
		})
	}
}
