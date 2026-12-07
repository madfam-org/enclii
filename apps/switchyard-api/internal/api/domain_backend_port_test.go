package api

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

func multiPortService(namespace, name string, ports ...int32) *corev1.Service {
	spec := make([]corev1.ServicePort, 0, len(ports))
	for _, port := range ports {
		spec = append(spec, corev1.ServicePort{Port: port})
	}
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec:       corev1.ServiceSpec{Ports: spec},
	}
}

// The live failure: `enclii domains add crea-erp.madfam.io --service nauta-web`
// built a route spec naming nauta-web:80. nauta-web publishes 3000, so
// resolveTunnelBackend refused the write and the hostname served cloudflared's
// 404 catch-all with a DNS record already in place.
func TestResolveTunnelBackendPortReadsTheLiveService(t *testing.T) {
	h := &Handler{
		logger:    testLogger(t),
		k8sClient: fakeKubeWithServices(k8sService("nauta", "nauta-web", 3000)),
	}
	service := &types.Service{Name: "nauta-web"}

	if got := h.resolveTunnelBackendPort(context.Background(), service, "nauta", 0); got != 3000 {
		t.Fatalf("want the port the Service actually exposes (3000), got %d", got)
	}
}

// An explicit declaration always wins: it is what the manifest author asked for.
func TestResolveTunnelBackendPortPrefersTheDeclaredPort(t *testing.T) {
	h := &Handler{
		logger:    testLogger(t),
		k8sClient: fakeKubeWithServices(k8sService("nauta", "nauta-web", 3000)),
	}
	service := &types.Service{Name: "nauta-web"}

	if got := h.resolveTunnelBackendPort(context.Background(), service, "nauta", 8080); got != 8080 {
		t.Fatalf("want the declared port 8080, got %d", got)
	}
}

// Where 80 was right before, it must still be chosen: this change must not
// move a hostname that was already working.
func TestResolveTunnelBackendPortFallsBackTo80(t *testing.T) {
	service := &types.Service{Name: "janua-api"}

	// No Kubernetes client at all.
	bare := &Handler{logger: testLogger(t)}
	if got := bare.resolveTunnelBackendPort(context.Background(), service, "janua", 0); got != 80 {
		t.Fatalf("no kube client: want 80, got %d", got)
	}

	// Client present, Service absent.
	h := &Handler{logger: testLogger(t), k8sClient: fakeKubeWithServices()}
	if got := h.resolveTunnelBackendPort(context.Background(), service, "janua", 0); got != 80 {
		t.Fatalf("missing Service: want 80, got %d", got)
	}

	// Empty namespace.
	if got := h.resolveTunnelBackendPort(context.Background(), service, "", 0); got != 80 {
		t.Fatalf("empty namespace: want 80, got %d", got)
	}

	// Nil service.
	if got := h.resolveTunnelBackendPort(context.Background(), nil, "janua", 0); got != 80 {
		t.Fatalf("nil service: want 80, got %d", got)
	}

	// A Service genuinely on 80.
	onEighty := &Handler{logger: testLogger(t), k8sClient: fakeKubeWithServices(k8sService("janua", "janua-api", 80))}
	if got := onEighty.resolveTunnelBackendPort(context.Background(), service, "janua", 0); got != 80 {
		t.Fatalf("Service on 80: want 80, got %d", got)
	}
}

// Several ports is genuinely ambiguous. Picking one at random would put an
// outage on the wrong side of a coin flip, so 80 is kept when it is among them
// and used as the fallback when it is not.
func TestResolveTunnelBackendPortDoesNotGuessBetweenSeveralPorts(t *testing.T) {
	service := &types.Service{Name: "multi"}

	withEighty := &Handler{logger: testLogger(t), k8sClient: fakeKubeWithServices(multiPortService("ns", "multi", 8080, 80, 9090))}
	if got := withEighty.resolveTunnelBackendPort(context.Background(), service, "ns", 0); got != 80 {
		t.Fatalf("80 among several: want 80, got %d", got)
	}

	withoutEighty := &Handler{logger: testLogger(t), k8sClient: fakeKubeWithServices(multiPortService("ns", "multi", 8080, 9090))}
	if got := withoutEighty.resolveTunnelBackendPort(context.Background(), service, "ns", 0); got != 80 {
		t.Fatalf("no 80 among several: want the 80 fallback rather than a guess, got %d", got)
	}
}

// targetPortService is a Service the way a repository that ships its own
// manifests writes it: one published port in front of a container port.
func targetPortService(namespace, name string, ports ...corev1.ServicePort) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec:       corev1.ServiceSpec{Ports: ports},
	}
}

func endpointSliceFor(namespace, service, portName string, port int32) *discoveryv1.EndpointSlice {
	return &discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{
			Name:      service + "-abc12",
			Namespace: namespace,
			Labels:    map[string]string{discoveryv1.LabelServiceName: service},
		},
		AddressType: discoveryv1.AddressTypeIPv4,
		Ports:       []discoveryv1.EndpointPort{{Name: &portName, Port: &port}},
	}
}

func fakeKubeWith(objects ...runtime.Object) *k8s.Client {
	return &k8s.Client{KubeClient: fake.NewSimpleClientset(objects...)}
}

// ceq on 2026-12-07: `runtime.port: 5800`, Service ceq-api publishes 80 with
// targetPort 5800. The gate refused ceq-api:5800 («exposes 80»).
func TestPublishedServicePortMapsANumericTargetPort(t *testing.T) {
	h := &Handler{
		logger: testLogger(t),
		k8sClient: fakeKubeWith(targetPortService("ceq", "ceq-api", corev1.ServicePort{
			Name: "http", Port: 80, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt32(5800),
		})),
	}
	service := &types.Service{Name: "ceq-api"}

	if got := h.publishedServicePort(context.Background(), service, "ceq", 5800); got != 80 {
		t.Fatalf("want the published port 80 for container port 5800, got %d", got)
	}
}

// asset-shells on 2026-12-07: `runtime.port: 8000`, Service publishes 80 with
// the NAMED targetPort "http"; only the EndpointSlice knows it is 8000.
func TestPublishedServicePortMapsANamedTargetPortThroughEndpointSlices(t *testing.T) {
	h := &Handler{
		logger: testLogger(t),
		k8sClient: fakeKubeWith(
			targetPortService("asset-shells", "asset-shells", corev1.ServicePort{
				Name: "http", Port: 80, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromString("http"),
			}),
			endpointSliceFor("asset-shells", "asset-shells", "http", 8000),
			// Another Service's slice in the same namespace must not be read
			// as this one's.
			endpointSliceFor("asset-shells", "asset-shells-web", "http", 8080),
		),
	}
	service := &types.Service{Name: "asset-shells"}

	if got := h.publishedServicePort(context.Background(), service, "asset-shells", 8000); got != 80 {
		t.Fatalf("want 80 for named targetPort resolving to 8000, got %d", got)
	}
	if got := h.publishedServicePort(context.Background(), service, "asset-shells", 8080); got != 8080 {
		t.Fatalf("asset-shells-web's container port must not map onto asset-shells, got %d", got)
	}
}

func TestPublishedServicePortLeavesEverythingElseToTheGate(t *testing.T) {
	ctx := context.Background()
	service := &types.Service{Name: "web"}
	published := targetPortService("ns", "web",
		corev1.ServicePort{Name: "http", Port: 80, TargetPort: intstr.FromInt32(3000)},
		corev1.ServicePort{Name: "admin", Port: 3000, TargetPort: intstr.FromInt32(9000)},
	)
	h := &Handler{logger: testLogger(t), k8sClient: fakeKubeWith(published)}

	// A port the Service publishes is already right, even when it is also
	// some other port's targetPort.
	if got := h.publishedServicePort(ctx, service, "ns", 3000); got != 3000 {
		t.Fatalf("published port: want 3000 unchanged, got %d", got)
	}
	// Nothing maps onto it: unchanged, and the gate refuses it with its own
	// message naming the published ports.
	if got := h.publishedServicePort(ctx, service, "ns", 4000); got != 4000 {
		t.Fatalf("unmapped port: want 4000 unchanged, got %d", got)
	}
	// A named targetPort with no EndpointSlice cannot be resolved; it is not
	// guessed.
	named := &Handler{logger: testLogger(t), k8sClient: fakeKubeWith(targetPortService("ns", "web",
		corev1.ServicePort{Name: "http", Port: 80, TargetPort: intstr.FromString("http")}))}
	if got := named.publishedServicePort(ctx, service, "ns", 8000); got != 8000 {
		t.Fatalf("unresolvable named targetPort: want 8000 unchanged, got %d", got)
	}
	// UDP ports are not tunnel backends.
	udp := &Handler{logger: testLogger(t), k8sClient: fakeKubeWith(targetPortService("ns", "web",
		corev1.ServicePort{Name: "dns", Port: 53, Protocol: corev1.ProtocolUDP, TargetPort: intstr.FromInt32(5353)}))}
	if got := udp.publishedServicePort(ctx, service, "ns", 5353); got != 5353 {
		t.Fatalf("UDP targetPort: want 5353 unchanged, got %d", got)
	}
	// No client, no namespace, no service, no Service in the cluster, no port.
	bare := &Handler{logger: testLogger(t)}
	if got := bare.publishedServicePort(ctx, service, "ns", 3000); got != 3000 {
		t.Fatalf("no kube client: want 3000, got %d", got)
	}
	if got := h.publishedServicePort(ctx, service, "", 3000); got != 3000 {
		t.Fatalf("empty namespace: want 3000, got %d", got)
	}
	if got := h.publishedServicePort(ctx, nil, "ns", 3000); got != 3000 {
		t.Fatalf("nil service: want 3000, got %d", got)
	}
	if got := h.publishedServicePort(ctx, &types.Service{Name: "absent"}, "ns", 3000); got != 3000 {
		t.Fatalf("missing Service: want 3000, got %d", got)
	}
	if got := h.publishedServicePort(ctx, service, "ns", 0); got != 0 {
		t.Fatalf("zero port: want 0 passed through, got %d", got)
	}
}

// Several Service ports forwarding to one container port are one listener;
// 80 is preferred so an existing :80 rule keeps reading as already right.
func TestPublishedServicePortPrefers80AmongEquivalentPorts(t *testing.T) {
	h := &Handler{
		logger: testLogger(t),
		k8sClient: fakeKubeWith(targetPortService("ns", "web",
			corev1.ServicePort{Name: "alt", Port: 8443, TargetPort: intstr.FromInt32(3000)},
			corev1.ServicePort{Name: "http", Port: 80, TargetPort: intstr.FromInt32(3000)},
		)),
	}
	if got := h.publishedServicePort(context.Background(), &types.Service{Name: "web"}, "ns", 3000); got != 80 {
		t.Fatalf("want 80 among equivalent ports, got %d", got)
	}
}
