package api

// Deciding which port a hostname's tunnel route should target.
//
// Five call sites hardcoded 80, and that is why `enclii domains add
// crea-erp.madfam.io --service nauta-web` produced a DNS record and a 404: the
// route spec named nauta-web:80, resolveTunnelBackend read the live Service,
// found it exposes 3000, and correctly refused to write a rule pointing at a
// port nothing listens on. The DNS half succeeded, the routing half was refused,
// and the hostname landed on cloudflared's catch-all — HTTP 404 with
// `server: cloudflare`, which is exactly what was observed.
//
// 80 was never a safe default; it was a guess that happens to be right for
// services that publish on 80 and silently wrong for every other. The live
// Service is the authority on which port it serves, so ask it.

import (
	"context"
	"strings"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

// fallbackTunnelBackendPort is what we use when the cluster cannot tell us
// anything. Unchanged from the previous hardcoded value so this cannot regress
// a hostname that was working: where 80 was right before, it is still chosen.
const fallbackTunnelBackendPort = 80

// resolveTunnelBackendPort picks the port a hostname's tunnel route should
// target, preferring, in order:
//
//  1. an explicit port the caller already resolved (a manifest's
//     `spec.domains[].port` or `spec.runtime.port`) — the declaration wins,
//     because it is the thing the author actually asked for;
//  2. the single port the live Kubernetes Service exposes;
//  3. 80.
//
// A Service exposing several ports is NOT guessed at: picking one would be a
// coin flip with an outage on the wrong side of it, so the fallback is used and
// the ambiguity is logged for a human to settle with an explicit declaration.
//
// namespace is passed IN rather than resolved here. Resolving it internally
// would issue a second environment/project lookup on paths that have already
// done one, which both doubles the query load and reorders the queries these
// handlers make — enough on its own to break callers that depend on the
// sequence. The caller already knows the namespace; asking it is cheaper and
// truthful.
func (h *Handler) resolveTunnelBackendPort(
	ctx context.Context,
	service *types.Service,
	namespace string,
	declaredPort int,
) int {
	if declaredPort > 0 {
		return declaredPort
	}
	if h == nil || service == nil || h.k8sClient == nil || h.k8sClient.Kube() == nil {
		return fallbackTunnelBackendPort
	}
	if strings.TrimSpace(namespace) == "" {
		return fallbackTunnelBackendPort
	}

	live, err := h.k8sClient.Kube().CoreV1().Services(namespace).Get(ctx, service.Name, metav1.GetOptions{})
	if err != nil || live == nil {
		// Not an error worth failing on: resolveTunnelBackend runs later and
		// refuses the write properly if the backend really is unusable. This is
		// only about choosing a better number than 80.
		h.logger.Debug(ctx, "Could not read the live Service to resolve a tunnel backend port; falling back",
			logging.String("service", service.Name),
			logging.String("namespace", namespace),
			logging.Int("fallback_port", fallbackTunnelBackendPort))
		return fallbackTunnelBackendPort
	}

	ports := live.Spec.Ports
	if len(ports) == 1 {
		return int(ports[0].Port)
	}
	if len(ports) > 1 {
		// If one of them IS 80, the historical default is at least a defensible
		// choice and keeps existing behaviour. Otherwise say so out loud.
		for _, port := range ports {
			if int(port.Port) == fallbackTunnelBackendPort {
				return fallbackTunnelBackendPort
			}
		}
		h.logger.Warn(ctx, "Service exposes several ports and none is 80; declare `port:` on the domain in enclii.yaml to choose one",
			logging.String("service", service.Name),
			logging.String("namespace", namespace),
			logging.String("exposed_ports", describeServicePorts(ports)),
			logging.Int("fallback_port", fallbackTunnelBackendPort))
	}

	return fallbackTunnelBackendPort
}

// publishedServicePort maps a declared port onto the Service port that
// publishes it.
//
// `runtime.port` in enclii.yaml is the CONTAINER port, and when a domain
// declares no `port:` of its own the route takes it. A repository that ships
// its own Service (GitOps: ceq, asset-shells) usually publishes 80 in front of
// that container port, so the route named ceq-api:5800, the control-plane gate
// refused it («exposes 80»), and the host kept a DNS record with no rule
// (2026-12-07). The repositories now declare `port: 80` on each domain; this
// makes the same manifest work without it.
//
// The declared port is returned unchanged when the Service already publishes
// it, when nothing maps onto it, or when the cluster cannot be read: the gate
// then decides, as before. Otherwise the Service port whose targetPort is the
// declared port is returned. A named targetPort ("http") is resolved through
// the Service's EndpointSlices, whose ports carry the Service port's name and
// the resolved container port. Several Service ports forwarding to the same
// container port are the same listener; 80 is preferred, then spec order.
func (h *Handler) publishedServicePort(
	ctx context.Context,
	service *types.Service,
	namespace string,
	declaredPort int,
) int {
	if declaredPort <= 0 || h == nil || service == nil || h.k8sClient == nil || h.k8sClient.Kube() == nil {
		return declaredPort
	}
	if strings.TrimSpace(namespace) == "" {
		return declaredPort
	}

	live, err := h.k8sClient.Kube().CoreV1().Services(namespace).Get(ctx, service.Name, metav1.GetOptions{})
	if err != nil || live == nil {
		return declaredPort
	}

	needsEndpoints := false
	for _, port := range live.Spec.Ports {
		if int(port.Port) == declaredPort {
			return declaredPort
		}
		if port.TargetPort.Type == intstr.String {
			needsEndpoints = true
		}
	}

	// Container port behind each named Service port, from EndpointSlices.
	// Only read when a named targetPort needs it; a failed read leaves the
	// named ports unresolved, never guessed.
	resolved := map[string]int{}
	if needsEndpoints {
		slices, listErr := h.k8sClient.Kube().DiscoveryV1().EndpointSlices(namespace).List(ctx, metav1.ListOptions{
			LabelSelector: discoveryv1.LabelServiceName + "=" + live.Name,
		})
		if listErr == nil && slices != nil {
			for _, slice := range slices.Items {
				for _, port := range slice.Ports {
					if port.Port == nil {
						continue
					}
					name := ""
					if port.Name != nil {
						name = *port.Name
					}
					resolved[name] = int(*port.Port)
				}
			}
		}
	}

	chosen := 0
	for _, port := range live.Spec.Ports {
		if port.Protocol != "" && port.Protocol != corev1.ProtocolTCP {
			continue
		}
		target := 0
		switch port.TargetPort.Type {
		case intstr.Int:
			target = port.TargetPort.IntValue()
		case intstr.String:
			target = resolved[port.Name]
		}
		if target != declaredPort {
			continue
		}
		if chosen == 0 || int(port.Port) == fallbackTunnelBackendPort {
			chosen = int(port.Port)
		}
	}
	if chosen == 0 {
		return declaredPort
	}

	h.logger.Info(ctx, "Declared port is the container port; routing to the Service port that forwards to it",
		logging.String("service", service.Name),
		logging.String("namespace", namespace),
		logging.Int("declared_port", declaredPort),
		logging.Int("service_port", chosen))
	return chosen
}
