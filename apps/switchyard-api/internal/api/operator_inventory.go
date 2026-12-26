package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
)

// Inventory reads preserve the Dispatch presentation contract while keeping
// cluster credentials and platform authorization entirely in Switchyard.
func (h *Handler) readPlatformInventory(ctx context.Context, action, operation string, req operatorOperationRequest) operatorOperationResponse {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var data any
	var err error
	switch action {
	case "alert-rules":
		if !req.DryRun || len(req.Scope) != 0 || len(req.Args) != 0 || operation != "ops.inventory.alert-rules" {
			return operatorReadFailed("ops.inventory.alert-rules", "inventory", action, errors.New("fixed inventory read requires an unscoped dry run"))
		}
		data = h.inventoryAlertRules(ctx)
	case "write-drain":
		if !req.DryRun || len(req.Scope) != 0 || len(req.Args) != 0 || operation != "ops.inventory.write-drain" {
			return operatorReadFailed("ops.inventory.write-drain", "inventory", action, errors.New("fixed inventory read requires an unscoped dry run"))
		}
		data = h.writeDrain(ctx)
	case "wal-queue":
		if !req.DryRun || len(req.Scope) != 0 || len(req.Args) != 0 || operation != "ops.inventory.wal-queue" {
			return operatorReadFailed("ops.inventory.wal-queue", "inventory", action, errors.New("fixed inventory read requires an unscoped dry run"))
		}
		data = h.walQueue(ctx)
	case "backup-space":
		if !req.DryRun || len(req.Scope) != 0 || len(req.Args) != 0 || operation != "ops.inventory.backup-space" {
			return operatorReadFailed("ops.inventory.backup-space", "inventory", action, errors.New("fixed inventory read requires an unscoped dry run"))
		}
		data = h.backupSpace(ctx)
	case "backup-dns", "backup-policy":
		if h.opsKubeClient() == nil {
			return operatorReadUnavailable(operation, "inventory", action, "kubernetes typed client is not configured")
		}
		if !req.DryRun || len(req.Scope) != 0 || len(req.Args) != 0 || operation != "ops.inventory."+action {
			return operatorReadFailed("ops.inventory."+action, "inventory", action, errors.New("fixed inventory read requires an unscoped dry run"))
		}
		if action == "backup-policy" {
			data, err = readBackupPolicy(ctx, h.opsKubeClient())
		} else {
			data, err = readBackupDNS(ctx, h.opsKubeClient())
		}
	case "topology", "network-policies":
		if h.opsKubeClient() == nil {
			return operatorReadUnavailable(operation, "inventory", action, "kubernetes typed client is not configured")
		}
		if action == "topology" {
			data, err = h.readInventoryTopology(ctx)
		} else {
			data, err = h.readInventoryNetworkPolicies(ctx)
		}
	case "applications", "volumes":
		if h.k8sClient == nil || h.k8sClient.DynamicClient == nil {
			return operatorReadUnavailable(operation, "inventory", action, "kubernetes dynamic client is not configured")
		}
		if action == "applications" {
			data, err = h.readInventoryApplications(ctx, operationNamespace(req, "argocd"))
		} else {
			data, err = h.readInventoryVolumes(ctx, operationNamespace(req, "longhorn-system"))
		}
	default:
		return operatorReadUnavailable(operation, "inventory", action, "unknown inventory adapter")
	}
	if err != nil {
		// Log only a bounded classification, never transport URLs, response bodies,
		// credentials, or resource names embedded in a Kubernetes error.
		failureClass := "upstream_unavailable"
		switch {
		case k8serrors.IsForbidden(err):
			failureClass = "permission_denied"
		case k8serrors.IsNotFound(err):
			failureClass = "resource_unavailable"
		case errors.Is(err, context.DeadlineExceeded), k8serrors.IsTimeout(err):
			failureClass = "timeout"
		case errors.Is(err, context.Canceled):
			failureClass = "canceled"
		}
		response := operatorReadFailed(operation, "inventory", action, errors.New("Cluster inventory is unavailable"))
		if h.logger != nil {
			h.logger.Warn(ctx, "Platform inventory read failed", logging.String("action", action), logging.String("operation_id", response.OperationID), logging.String("failure_class", failureClass))
		}
		return response
	}
	return operatorReadSuccess(operation, "inventory", action, data)
}

func inventoryTimestamp(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

func inventoryBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	index := min(int(math.Log2(float64(n))/10), len(units)-1)
	return fmt.Sprintf("%.1f %s", float64(n)/math.Pow(1024, float64(index)), units[index])
}

func inventoryCPU(n int64) string {
	if n == 0 {
		return "0"
	}
	if n < 1000 {
		return fmt.Sprintf("%dm", n)
	}
	return fmt.Sprintf("%.1f cores", float64(n)/1000)
}
