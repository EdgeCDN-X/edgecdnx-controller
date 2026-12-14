package builder

import (
	"strings"
	"testing"

	api "github.com/EdgeCDN-X/edgecdnx-controller/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestCacheIngressPurgeGeneration(t *testing.T) {
	manyEvents := make([]api.CachePurgeEvent, 12)
	for i := range manyEvents {
		manyEvents[i].Identifier = int64(i + 1)
	}

	service := api.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "service", Namespace: "tenant"},
		Spec: api.ServiceSpec{
			OriginType:    api.OriginTypeStatic,
			StaticOrigins: []api.StaticOriginSpec{{Scheme: "Http", Port: 80}},
		},
	}
	for _, tc := range []struct {
		name   string
		events []api.CachePurgeEvent
		suffix string
	}{
		{name: "no purge"},
		{name: "first purge", events: []api.CachePurgeEvent{{Identifier: 1}}, suffix: ":purge:1"},
		{name: "subsequent purge", events: []api.CachePurgeEvent{{Identifier: 1}, {Identifier: 11}}, suffix: ":purge:11"},
		{name: "more than ten events", events: manyEvents, suffix: ":purge:12"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service.Spec.CachePurgeEvents = tc.events
			builder := NewCacheIngressBuilder(service.Name, service.Namespace, CacheIngressBuilderConfig{})
			builder.WithService(service)
			ingress, _, err := builder.Build()
			if err != nil {
				t.Fatal(err)
			}
			snippet := ingress.Annotations["nginx.ingress.kubernetes.io/configuration-snippet"]
			for _, directive := range []string{"proxy_cache_key ", "add_header X-Cache-Key "} {
				want := directive + "$proxy_host$uri$is_args$args" + tc.suffix + ";"
				if !strings.Contains(snippet, want) {
					t.Fatalf("configuration snippet does not contain %q: %s", want, snippet)
				}
			}
		})
	}
}

func TestCacheIngressCORSHeaders(t *testing.T) {
	service := api.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "service", Namespace: "tenant"},
		Spec: api.ServiceSpec{
			OriginType:    api.OriginTypeStatic,
			StaticOrigins: []api.StaticOriginSpec{{Scheme: "Http", Port: 80}},
		},
	}
	for _, tc := range []struct {
		name        string
		cors        api.CorsSpec
		wantHeaders string
		wantEnabled bool
	}{
		{name: "unset"},
		{name: "default headers", cors: api.CorsSpec{AllowOrigin: "https://example.com"}, wantEnabled: true},
		{name: "explicit headers", cors: api.CorsSpec{AllowHeaders: "Content-Type, X-Custom"}, wantHeaders: "Content-Type, X-Custom", wantEnabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service.Spec.Cors = tc.cors
			builder := NewCacheIngressBuilder(service.Name, service.Namespace, CacheIngressBuilderConfig{})
			builder.WithService(service)
			ingress, _, err := builder.Build()
			if err != nil {
				t.Fatal(err)
			}
			headers, present := ingress.Annotations["nginx.ingress.kubernetes.io/cors-allow-headers"]
			if headers != tc.wantHeaders || present != (tc.wantHeaders != "") {
				t.Fatalf("CORS headers annotation = %q, present %t", headers, present)
			}
			enabled := ingress.Annotations["nginx.ingress.kubernetes.io/enable-cors"] == "true"
			if enabled != tc.wantEnabled {
				t.Fatalf("CORS enabled = %t, want %t", enabled, tc.wantEnabled)
			}
		})
	}
}
