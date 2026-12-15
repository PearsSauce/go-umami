package domain

import (
	"encoding/json"
	"testing"
)

func TestWidgetCatalogHas16CanonicalTypes(t *testing.T) {
	if len(WidgetCatalog) != 16 {
		t.Fatalf("expected 16 canonical board widget types, got %d", len(WidgetCatalog))
	}
}

func TestValidateWidgetsAcceptsValidAndRejectsInvalid(t *testing.T) {
	valid, err := ValidateWidgets([]WidgetConfig{
		{Type: "kpi_stats", ColSpan: 12, RowSpan: 1, Config: json.RawMessage(`{"tz":"Asia/Shanghai"}`)},
		{Type: "web_vitals", Title: "首页 CWV", ColSpan: 6, RowSpan: 1},
	})
	if err != nil {
		t.Fatalf("expected valid widgets: %v", err)
	}
	if len(valid) != 2 || valid[0].ID == "" || valid[0].Title == "" {
		t.Fatalf("unexpected normalized widgets: %+v", valid)
	}

	if _, err := ValidateWidgets([]WidgetConfig{{Type: "unknown_widget"}}); err == nil {
		t.Fatal("expected unsupported widget type to fail")
	}
	if _, err := ValidateWidgets([]WidgetConfig{{Type: "kpi_stats", ColSpan: 13}}); err == nil {
		t.Fatal("expected out-of-range col_span to fail")
	}
	tooMany := make([]WidgetConfig, MaxWidgetsPerBoard+1)
	for i := range tooMany {
		tooMany[i] = WidgetConfig{Type: "kpi_stats"}
	}
	if _, err := ValidateWidgets(tooMany); err == nil {
		t.Fatal("expected >18 widgets to fail")
	}
}
