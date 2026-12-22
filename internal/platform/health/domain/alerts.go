package domain

import "time"

const Window = 5 * time.Minute

// Evaluate 从单写者保留的样本计算告警，首次采样用进程启动以来的计数，避免遗漏启动期拒绝。
func Evaluate(s *Snapshot, history []*Snapshot) {
	s.Alerts = []Alert{}
	alert := func(code, src, level string) {
		s.Alerts = append(s.Alerts, Alert{Code: code, Source: src, Level: level})
	}
	full := len(history) > 0 && s.SampledAt.Sub(history[0].SampledAt) >= Window
	for i := range s.Queues {
		q := &s.Queues[i]
		if !q.OldestAt.IsZero() {
			q.Age = max(0, int64(s.SampledAt.Sub(q.OldestAt).Seconds()))
		}
		if q.Stopped {
			alert("stopped", q.Name, "critical")
		}
		if q.Age > 60 {
			alert("oldest", q.Name, "warning")
		}
		if q.CapacityBytes > 0 {
			ratio := float64(q.UsedBytes) / float64(q.CapacityBytes)
			if ratio >= 0.9 {
				alert("capacity", q.Name, "critical")
			} else if ratio >= 0.7 {
				alert("capacity", q.Name, "warning")
			}
		} else if q.Capacity > 0 && q.Pending >= q.Capacity {
			alert("capacity", q.Name, "critical")
		}
		var first Queue
		growing := full
		prior := 0
		for j, h := range history {
			if i >= len(h.Queues) || h.Queues[i].Name != q.Name {
				growing = false
				continue
			}
			old := h.Queues[i]
			if j == 0 {
				first = old
			}
			if old.Pending < prior {
				growing = false
			}
			prior = old.Pending
		}
		if growing && q.Pending >= prior && q.Pending > first.Pending {
			alert("growing", q.Name, "warning")
		}
		if q.Dropped > first.Dropped || q.Rejected > first.Rejected {
			alert("loss", q.Name, "critical")
		}
		good := q.Successes - min(first.Successes, q.Successes)
		bad := q.Failures - min(first.Failures, q.Failures)
		if n := good + bad; n > 0 {
			q.FailureRatio = float64(bad) / float64(n)
		}
		if q.FailureRatio > 0.01 {
			alert("flush_errors", q.Name, "warning")
		}
	}
	for i, p := range s.Pools {
		if !full || !busy(p) {
			continue
		}
		sustained := true
		for _, h := range history {
			if i >= len(h.Pools) || !busy(h.Pools[i]) {
				sustained = false
				break
			}
		}
		if sustained {
			alert("pool_busy", p.Name, "warning")
		}
	}
	if s.Backlog == nil {
		alert("probe_failed", "primary", "critical")
	} else {
		if s.Backlog.RollupSeconds > 300 {
			alert("rollup", "primary", "warning")
		}
		if s.Backlog.BackfillSeconds > 86400 {
			alert("backfill", "primary", "warning")
		}
		if s.Backlog.FailedCompression > 0 {
			alert("compression", "primary", "critical")
		}
	}
	if s.ReplicaConfigured {
		if s.ReplicaLag == nil {
			alert("probe_failed", "replica", "warning")
		} else if *s.ReplicaLag > 30 {
			alert("lag", "replica", "warning")
		}
	}
	if s.GCFailures >= 2 {
		alert("gc", "primary", "critical")
	}
	if s.DatabaseStatus == "blocked" || s.DatabaseStatus == "unknown" {
		alert("preflight", "primary", "critical")
	}
	if s.DatabaseStatus == "degraded" && s.TimescaleVersion != "" {
		alert("preflight", "primary", "warning")
	}
}

func busy(p Pool) bool { return p.Capacity > 0 && float64(p.Acquired)/float64(p.Capacity) > 0.85 }
