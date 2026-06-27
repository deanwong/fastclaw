package gateway

import (
	"context"
	"fmt"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

const (
	directFSUsageLeaseName     = "directfs_usage_scan"
	directFSUsageLeaseTTL      = 5 * time.Minute
	directFSUsageScanInterval  = 5 * time.Minute
	directFSUsageScanStaleAge  = 30 * time.Minute
	directFSUsageScanBatchSize = 100
	directFSUsageScanTimeout   = 2 * time.Minute
)

func (g *Gateway) runDirectFSUsageScanner(ctx context.Context) {
	leaseStore, ok := g.store.(store.SystemLeaseStore)
	if !ok {
		logx.Warn(ctx, "directfs usage scanner disabled: store has no system lease support")
		return
	}
	ticker := time.NewTicker(directFSUsageScanInterval)
	defer ticker.Stop()

	runOnce := func() {
		acquired, err := leaseStore.AcquireSystemLease(ctx, directFSUsageLeaseName, g.leaseHolderID(), directFSUsageLeaseTTL)
		if err != nil {
			logx.Warn(ctx, "directfs usage scanner lease acquire failed", "error", err)
			return
		}
		if !acquired {
			return
		}
		defer func() {
			if err := leaseStore.ReleaseSystemLease(context.Background(), directFSUsageLeaseName, g.leaseHolderID()); err != nil {
				logx.Warn(ctx, "directfs usage scanner lease release failed", "error", err)
			}
		}()
		scanCtx, cancel := context.WithTimeout(ctx, directFSUsageScanTimeout)
		defer cancel()
		staleBefore := time.Now().UTC().Add(-directFSUsageScanStaleAge)
		logx.Info(ctx, "directfs usage scan batch start",
			"lease_holder", g.leaseHolderID(),
			"stale_before", staleBefore,
			"limit", directFSUsageScanBatchSize,
		)
		start := time.Now()
		res, err := g.usageScanner.ScanBatch(scanCtx, workspace.DirectFSUsageScanOptions{
			StaleBefore: staleBefore,
			Limit:       directFSUsageScanBatchSize,
		})
		if err != nil {
			logx.Warn(ctx, "directfs usage scan failed", "error", err)
			return
		}
		logx.Info(ctx, "directfs usage scan batch complete",
			"lease_holder", g.leaseHolderID(),
			"scanned", res.Scanned,
			"failed", res.Failed,
			"hot_bytes", res.TotalHotBytes,
			"duration", time.Since(start).String(),
		)
		if res.Scanned > 0 {
			logx.Info(ctx, "directfs usage scan complete",
				"scanned", res.Scanned,
				"failed", res.Failed,
				"hot_bytes", res.TotalHotBytes,
				"duration", time.Since(start).String())
		}
	}

	runOnce()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runOnce()
		}
	}
}

func (g *Gateway) leaseHolderID() string {
	if g == nil {
		return ""
	}
	if g.holderID != "" {
		return g.holderID
	}
	return fmt.Sprintf("%p", g)
}
