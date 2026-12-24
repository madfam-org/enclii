package addons

import (
	"context"
	"errors"
	"fmt"

	networkingv1 "k8s.io/api/networking/v1"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/netpolicy"
)

// buildControlPlaneEgressPolicy: see netpolicy.CNPGControlPlaneEgress.
func buildControlPlaneEgressPolicy(namespace, resourceName string) *networkingv1.NetworkPolicy {
	return netpolicy.CNPGControlPlaneEgress(namespace, resourceName)
}

// ensureControlPlaneEgress creates or converges the policy; it is idempotent.
func (p *PostgresProvisioner) ensureControlPlaneEgress(ctx context.Context, namespace, resourceName string) error {
	if p == nil || p.k8sClient == nil || p.k8sClient.Clientset == nil && p.k8sClient.KubeClient == nil || namespace == "" || resourceName == "" {
		return fmt.Errorf("control-plane egress: cluster client or addon identity unavailable")
	}
	return p.k8sClient.EnsureNetworkPolicy(ctx, buildControlPlaneEgressPolicy(namespace, resourceName))
}

// CNPGOperatorNamespace is where the CloudNativePG operator runs.
const CNPGOperatorNamespace = netpolicy.CNPGOperatorNamespace

const cnpgInstanceStatusPort = netpolicy.CNPGInstanceStatusPort

// buildOperatorIngressPolicy: see netpolicy.CNPGOperatorIngress.
func buildOperatorIngressPolicy(namespace, resourceName string) *networkingv1.NetworkPolicy {
	return netpolicy.CNPGOperatorIngress(namespace, resourceName)
}

// ensureOperatorIngress creates or converges the policy; it is idempotent.
func (p *PostgresProvisioner) ensureOperatorIngress(ctx context.Context, namespace, resourceName string) error {
	if p == nil || p.k8sClient == nil || p.k8sClient.Clientset == nil && p.k8sClient.KubeClient == nil || namespace == "" || resourceName == "" {
		return fmt.Errorf("operator ingress: cluster client or addon identity unavailable")
	}
	return p.k8sClient.EnsureNetworkPolicy(ctx, buildOperatorIngressPolicy(namespace, resourceName))
}

// ensureCNPGNetworkPolicies converges both policies a CNPG cluster needs in a
// default-deny namespace: instances out to the API server, operator in to the
// instances. Both are attempted; the errors are joined.
func (p *PostgresProvisioner) ensureCNPGNetworkPolicies(ctx context.Context, namespace, resourceName string) error {
	return errors.Join(p.ensureControlPlaneEgress(ctx, namespace, resourceName), p.ensureOperatorIngress(ctx, namespace, resourceName))
}
