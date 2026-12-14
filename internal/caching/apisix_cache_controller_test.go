package caching

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	infrastructurev1alpha1 "github.com/EdgeCDN-X/edgecdnx-controller/api/v1alpha1"
	apisixv2 "github.com/apache/apisix-ingress-controller/api/v2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

func TestApacheApisixRouteAccessLogging(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := infrastructurev1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := apisixv2.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	service := &infrastructurev1alpha1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "video", Namespace: "customer-a", UID: "service-uid"},
		Spec: infrastructurev1alpha1.ServiceSpec{
			OriginType:    infrastructurev1alpha1.OriginTypeStatic,
			StaticOrigins: []infrastructurev1alpha1.StaticOriginSpec{{Upstream: "origin.example"}},
			Cache:         "apisix",
		},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(service).Build()
	reconciler := &ApacheApisixCacheReconciler{Client: k8sClient, Scheme: scheme}

	for _, drift := range []bool{false, true} {
		if err := reconciler.reconcileRoute(ctx, service); err != nil {
			t.Fatal(err)
		}
		route := &apisixv2.ApisixRoute{}
		if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(service), route); err != nil {
			t.Fatal(err)
		}
		found := false
		for i := range route.Spec.HTTP[0].Plugins {
			plugin := &route.Spec.HTTP[0].Plugins[i]
			if plugin.Name != "http-logger" {
				continue
			}
			found = true
			var config struct {
				URI       string            `json:"uri"`
				LogFormat map[string]string `json:"log_format"`
			}
			if err := json.Unmarshal(plugin.Config.Raw, &config); err != nil {
				t.Fatal(err)
			}
			if !plugin.Enable || config.URI != "http://cdn-log-forwarder.edgecdnx-cache.svc:9880/cdn.ingest" {
				t.Fatalf("unexpected logging target or disabled plugin: %+v", config)
			}
			want := map[string]string{
				"v": "1", "time": "$msec", "request_id": "$request_id",
				"service": "customer-a/video", "service_uid": "service-uid", "cache_class": "apisix",
				"node": "$hostname", "host": "$host", "method": "$request_method", "status": "$status",
				"body_bytes_sent": "$body_bytes_sent", "upstream_bytes_received": "$upstream_bytes_received",
				"upstream_bytes_sent": "$upstream_bytes_sent", "cache_status": "$upstream_cache_status",
				"request_time": "$request_time",
			}
			if !reflect.DeepEqual(config.LogFormat, want) {
				t.Fatalf("unexpected access log format: %#v", config.LogFormat)
			}
			if !drift {
				plugin.Config.Raw = []byte(`{"uri":"http://wrong","log_format":{"service":"spoofed","v":"0"}}`)
			}
		}
		if !found {
			t.Fatal("http-logger plugin not found")
		}
		if !drift {
			if err := k8sClient.Update(ctx, route); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestApacheApisixRouteQueryParamFilter(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := infrastructurev1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := apisixv2.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	service := &infrastructurev1alpha1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "edge-service", Namespace: "tenant"},
		Spec: infrastructurev1alpha1.ServiceSpec{
			OriginType:    infrastructurev1alpha1.OriginTypeStatic,
			StaticOrigins: []infrastructurev1alpha1.StaticOriginSpec{{Upstream: "origin.example"}},
			Cache:         "apisix",
		},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(service).Build()
	reconciler := &ApacheApisixCacheReconciler{Client: k8sClient, Scheme: scheme}

	check := func(params, want []string) {
		t.Helper()
		service.Spec.CacheKeySpec.QueryParams = params
		if err := reconciler.reconcileRoute(ctx, service); err != nil {
			t.Fatal(err)
		}
		route := &apisixv2.ApisixRoute{}
		if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(service), route); err != nil {
			t.Fatal(err)
		}
		var cacheKeys []string
		for _, plugin := range route.Spec.HTTP[0].Plugins {
			if plugin.Name == "proxy-cache" {
				var cacheConfig struct {
					CacheKey []string `json:"cache_key"`
				}
				if err := json.Unmarshal(plugin.Config.Raw, &cacheConfig); err != nil {
					t.Fatal(err)
				}
				cacheKeys = cacheConfig.CacheKey
				break
			}
		}
		if wantKeys := []string{"$host", "$uri", "$is_args", "$args"}; !reflect.DeepEqual(cacheKeys, wantKeys) {
			t.Fatalf("cache key = %v, want %v", cacheKeys, wantKeys)
		}
		for _, plugin := range route.Spec.HTTP[0].Plugins {
			if plugin.Name != "query-param-filter" {
				continue
			}
			if !plugin.Enable {
				t.Fatal("query-param-filter should be enabled")
			}
			var config struct {
				Conf string `json:"conf"`
			}
			if err := json.Unmarshal(plugin.Config.Raw, &config); err != nil {
				t.Fatal(err)
			}
			var got []string
			if err := json.Unmarshal([]byte(config.Conf), &got); err != nil {
				t.Fatalf("invalid allowlist %q: %v", config.Conf, err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("query parameter allowlist = %#v, want %#v", got, want)
			}
			return
		}
		t.Fatal("query-param-filter plugin not found")
	}

	check(nil, []string{})
	check([]string{"page", `quoted"name`, `back\slash`}, []string{"page", `quoted"name`, `back\slash`})
	check([]string{"language"}, []string{"language"})
	check([]string{}, []string{})
}

func TestApacheApisixRoutePurgeGeneration(t *testing.T) {
	for _, originType := range []string{infrastructurev1alpha1.OriginTypeStatic, infrastructurev1alpha1.OriginTypeS3} {
		t.Run(originType, func(t *testing.T) {
			ctx := context.Background()
			scheme := runtime.NewScheme()
			for _, add := range []func(*runtime.Scheme) error{infrastructurev1alpha1.AddToScheme, apisixv2.AddToScheme} {
				if err := add(scheme); err != nil {
					t.Fatal(err)
				}
			}
			service := &infrastructurev1alpha1.Service{
				ObjectMeta: metav1.ObjectMeta{Name: "service", Namespace: "tenant", UID: "uid"},
				Spec: infrastructurev1alpha1.ServiceSpec{
					OriginType: originType, Cache: "apisix",
					StaticOrigins: []infrastructurev1alpha1.StaticOriginSpec{{Upstream: "origin.example"}},
					S3OriginSpec:  []infrastructurev1alpha1.S3OriginSpec{testS3Origin()},
				},
			}
			k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(service).Build()
			r := &ApacheApisixCacheReconciler{Client: k8sClient, Scheme: scheme}
			var original []string
			for _, tc := range []struct {
				events []infrastructurev1alpha1.CachePurgeEvent
				suffix string
			}{
				{},
				{events: []infrastructurev1alpha1.CachePurgeEvent{{Identifier: 1}}, suffix: ":purge:1"},
				{events: []infrastructurev1alpha1.CachePurgeEvent{{Identifier: 2}, {Identifier: 11}}, suffix: ":purge:11"},
			} {
				service.Spec.CachePurgeEvents = tc.events
				if err := r.reconcileRoute(ctx, service); err != nil {
					t.Fatal(err)
				}
				route := &apisixv2.ApisixRoute{}
				if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(service), route); err != nil {
					t.Fatal(err)
				}
				var keys []string
				for _, plugin := range route.Spec.HTTP[0].Plugins {
					if plugin.Name == "proxy-cache" {
						var config struct {
							Keys []string `json:"cache_key"`
						}
						if err := json.Unmarshal(plugin.Config.Raw, &config); err != nil {
							t.Fatal(err)
						}
						keys = config.Keys
					}
				}
				if len(keys) == 0 {
					t.Fatal("proxy-cache key missing")
				}
				if tc.suffix == "" {
					original = keys
					continue
				}
				want := append(append([]string{}, original...), tc.suffix)
				if !reflect.DeepEqual(keys, want) {
					t.Fatalf("cache key = %v, want %v", keys, want)
				}
			}
		})
	}
}

func TestApacheApisixRouteSecureURLs(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := infrastructurev1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := apisixv2.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	service := &infrastructurev1alpha1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "edge-service", Namespace: "tenant"},
		Spec: infrastructurev1alpha1.ServiceSpec{
			OriginType:    infrastructurev1alpha1.OriginTypeStatic,
			StaticOrigins: []infrastructurev1alpha1.StaticOriginSpec{{Upstream: "origin.example"}},
			Cache:         "apisix",
		},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(service).Build()
	reconciler := &ApacheApisixCacheReconciler{Client: k8sClient, Scheme: scheme}

	check := func(wantKeys []map[string]string, wantProxies []string) {
		t.Helper()
		if err := reconciler.reconcileRoute(ctx, service); err != nil {
			t.Fatal(err)
		}
		route := &apisixv2.ApisixRoute{}
		if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(service), route); err != nil {
			t.Fatal(err)
		}
		guardFound := false
		for _, plugin := range route.Spec.HTTP[0].Plugins {
			if plugin.Name != "serverless-post-function" {
				continue
			}
			guardFound = true
			var guard struct {
				Phase     string   `json:"phase"`
				Functions []string `json:"functions"`
			}
			if !plugin.Enable {
				t.Fatal("secure URL cache guard is disabled")
			}
			if err := json.Unmarshal(plugin.Config.Raw, &guard); err != nil {
				t.Fatal(err)
			}
			if guard.Phase != "header_filter" || !reflect.DeepEqual(guard.Functions, []string{secureURLCacheGuard}) {
				t.Fatal("incorrect secure URL cache guard")
			}
		}
		if guardFound != (wantKeys != nil) {
			t.Fatal("secure URL cache guard must accompany secure-urls")
		}
		for _, plugin := range route.Spec.HTTP[0].Plugins {
			if plugin.Name != "secure-urls" {
				continue
			}
			if wantKeys == nil || !plugin.Enable {
				t.Fatal("unexpected or disabled secure-urls plugin")
			}
			var data struct {
				Conf struct {
					Keys            []map[string]string `json:"secure_keys"`
					DisablePrefixes bool                `json:"disable_prefixes"`
					BindClientIP    bool                `json:"bind_client_ip"`
					TrustedProxies  []string            `json:"trusted_proxies"`
				} `json:"conf"`
			}
			if err := json.Unmarshal(plugin.Config.Raw, &data); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(data.Conf.Keys, wantKeys) ||
				data.Conf.DisablePrefixes != service.Spec.SecureURL.DisablePrefixes ||
				data.Conf.BindClientIP != service.Spec.SecureURL.BindClientIP ||
				!reflect.DeepEqual(data.Conf.TrustedProxies, wantProxies) {
				t.Fatal("secure URL route settings do not match the service and operator configuration")
			}
			return
		}
		if wantKeys != nil {
			t.Fatal("secure-urls plugin not found")
		}
	}

	check(nil, nil)
	service.Spec.SecureKeys = []infrastructurev1alpha1.SecureKeySpec{
		{Name: "old", Value: "old-secret"},
		{Name: "new", Value: "new-secret"},
	}
	service.Spec.SecureURL = infrastructurev1alpha1.SecureURLSpec{
		DisablePrefixes: true,
		BindClientIP:    true,
	}
	keys := []map[string]string{{"name": "old", "value": "old-secret"}, {"name": "new", "value": "new-secret"}}
	check(keys, []string{})
	reconciler.TrustedProxies = []string{"192.0.2.0/24", "2001:db8::/32"}
	check(keys, []string{"192.0.2.0/24", "2001:db8::/32"})
	reconciler.TrustedProxies = []string{"198.51.100.0/24"}
	check(keys, []string{"198.51.100.0/24"})
	reconciler.TrustedProxies = nil
	service.Spec.SecureKeys = service.Spec.SecureKeys[1:]
	check([]map[string]string{{"name": "new", "value": "new-secret"}}, []string{})
	service.Spec.SecureKeys = nil
	check(nil, nil)
}

func TestApacheApisixRouteRewrites(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := infrastructurev1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := apisixv2.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	service := &infrastructurev1alpha1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "edge-service", Namespace: "tenant"},
		Spec: infrastructurev1alpha1.ServiceSpec{
			OriginType:    infrastructurev1alpha1.OriginTypeStatic,
			StaticOrigins: []infrastructurev1alpha1.StaticOriginSpec{{Upstream: "origin.example"}},
			Cache:         "apisix",
			Cors:          infrastructurev1alpha1.CorsSpec{AllowOrigin: "https://example.com"},
			Path: infrastructurev1alpha1.PathSpec{
				Paths:   []string{"/images/*", "/files/*"},
				Rewrite: "/legacy",
			},
		},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(service).Build()
	reconciler := &ApacheApisixCacheReconciler{Client: k8sClient, Scheme: scheme}

	check := func(want []string) {
		t.Helper()
		if err := reconciler.reconcileRoute(ctx, service); err != nil {
			t.Fatal(err)
		}
		route := &apisixv2.ApisixRoute{}
		if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(service), route); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(route.Spec.HTTP[0].Match.Paths, service.Spec.Path.Paths) {
			t.Fatalf("route paths changed: %v", route.Spec.HTTP[0].Match.Paths)
		}
		plugins := make(map[string]apisixv2.ApisixRoutePlugin)
		for _, plugin := range route.Spec.HTTP[0].Plugins {
			plugins[plugin.Name] = plugin
		}
		if !plugins["proxy-cache"].Enable || !plugins["cors"].Enable {
			t.Fatal("proxy-cache and CORS plugins should be preserved")
		}
		plugin, found := plugins["proxy-rewrite"]
		if want == nil {
			if found {
				t.Fatal("proxy-rewrite should be absent")
			}
			return
		}
		if !found || !plugin.Enable {
			t.Fatal("proxy-rewrite should be enabled")
		}
		var config struct {
			RegexURI []string `json:"regex_uri"`
		}
		if err := json.Unmarshal(plugin.Config.Raw, &config); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(config.RegexURI, want) {
			t.Fatalf("regex_uri = %#v, want %#v", config.RegexURI, want)
		}
	}

	check(nil)
	service.Spec.Path.Rewrites = []infrastructurev1alpha1.PathRewriteRule{
		{Pattern: "^/images/(.*)$", Replacement: "/assets/$1"},
		{Pattern: "^/files/(.*)$", Replacement: "/$1"},
	}
	check([]string{"^/images/(.*)$", "/assets/$1", "^/files/(.*)$", "/$1"})
	service.Spec.Path.Rewrites = []infrastructurev1alpha1.PathRewriteRule{
		{Pattern: "^/files/(.*)$", Replacement: "/new/$1"},
		{Pattern: "^/images/(.*)$", Replacement: "/assets/$1"},
	}
	check([]string{"^/files/(.*)$", "/new/$1", "^/images/(.*)$", "/assets/$1"})
	service.Spec.Path.Rewrites = nil
	check(nil)
}

func TestApacheApisixRouteCORS(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := infrastructurev1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := apisixv2.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	service := &infrastructurev1alpha1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "edge-service", Namespace: "tenant"},
		Spec: infrastructurev1alpha1.ServiceSpec{
			OriginType:    infrastructurev1alpha1.OriginTypeStatic,
			StaticOrigins: []infrastructurev1alpha1.StaticOriginSpec{{Upstream: "origin.example"}},
			Cache:         "apisix",
		},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(service).Build()
	reconciler := &ApacheApisixCacheReconciler{Client: k8sClient, Scheme: scheme}

	check := func(want map[string]any) {
		t.Helper()
		if err := reconciler.reconcileRoute(ctx, service); err != nil {
			t.Fatal(err)
		}
		route := &apisixv2.ApisixRoute{}
		if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(service), route); err != nil {
			t.Fatal(err)
		}
		var found *apisixv2.ApisixRoutePlugin
		cacheFound := false
		for i := range route.Spec.HTTP[0].Plugins {
			plugin := &route.Spec.HTTP[0].Plugins[i]
			if plugin.Name == "cors" {
				found = plugin
			}
			if plugin.Name == "proxy-cache" && plugin.Enable {
				cacheFound = true
			}
		}
		if !cacheFound {
			t.Fatal("proxy-cache plugin should be preserved")
		}
		if want == nil {
			if found != nil {
				t.Fatal("CORS plugin should be absent")
			}
			return
		}
		if found == nil || !found.Enable {
			t.Fatal("CORS plugin should be enabled")
		}
		var config map[string]any
		if err := json.Unmarshal(found.Config.Raw, &config); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(config, want) {
			t.Fatalf("CORS config = %#v, want %#v", config, want)
		}
	}

	check(nil)
	service.Spec.Cors = infrastructurev1alpha1.CorsSpec{
		AllowOrigin:      "https://one.example, https://two.example",
		AllowMethods:     "GET, POST",
		AllowCredentials: true,
	}
	check(map[string]any{
		"allow_origins":    "https://one.example,https://two.example",
		"allow_methods":    "GET,POST",
		"allow_credential": true,
		"allow_headers":    "DNT,Keep-Alive,User-Agent,X-Requested-With,If-Modified-Since,Cache-Control,Content-Type,Range,Authorization",
	})
	service.Spec.Cors = infrastructurev1alpha1.CorsSpec{AllowOrigin: "https://one.example"}
	check(map[string]any{"allow_origins": "https://one.example", "allow_credential": false})

	service.Spec.Cors = infrastructurev1alpha1.CorsSpec{AllowHeaders: " Content-Type, X-Custom "}
	check(map[string]any{"allow_headers": "Content-Type,X-Custom", "allow_credential": false})
	service.Spec.Cors = infrastructurev1alpha1.CorsSpec{
		AllowOrigin: "https://one.example", AllowMethods: "GET", AllowHeaders: "Authorization, X-Custom", AllowCredentials: true,
	}
	check(map[string]any{
		"allow_origins": "https://one.example", "allow_methods": "GET",
		"allow_headers": "Authorization,X-Custom", "allow_credential": true,
	})
	service.Spec.Cors.AllowHeaders = " ** "
	check(map[string]any{
		"allow_origins": "https://one.example", "allow_methods": "GET",
		"allow_headers": "**", "allow_credential": true,
	})
	service.Spec.Cors.AllowHeaders = " * "
	if err := reconciler.reconcileRoute(ctx, service); err == nil || !strings.Contains(err.Error(), "allowHeaders") {
		t.Fatalf("expected credentialed wildcard header error, got %v", err)
	}

	for _, cors := range []infrastructurev1alpha1.CorsSpec{
		{AllowCredentials: true},
		{AllowCredentials: true, AllowOrigin: "*", AllowMethods: "GET"},
		{AllowCredentials: true, AllowOrigin: "https://one.example", AllowMethods: "*"},
		{AllowCredentials: true, AllowOrigin: "https://one.example"},
	} {
		service.Spec.Cors = cors
		if err := reconciler.reconcileRoute(ctx, service); err == nil || !strings.Contains(err.Error(), "requires explicit") {
			t.Fatalf("expected credentialed wildcard/default error for %+v, got %v", cors, err)
		}
	}
	service.Spec.Cors = infrastructurev1alpha1.CorsSpec{AllowOrigin: "https://one.example"}
	check(map[string]any{"allow_origins": "https://one.example", "allow_credential": false})
	service.Spec.Cors = infrastructurev1alpha1.CorsSpec{}
	check(nil)
}

func TestApacheApisixCacheReconcilerReconcilesUpstreamList(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := infrastructurev1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := apisixv2.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	service := &infrastructurev1alpha1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "edge-service", Namespace: "tenant"},
		Spec: infrastructurev1alpha1.ServiceSpec{
			OriginType: infrastructurev1alpha1.OriginTypeStatic,
			Domain:     "www.example.com",
			Cache:      "apache-apisix",
			Path:       infrastructurev1alpha1.PathSpec{Paths: []string{"/", "/images/*"}},
			HostAliases: []infrastructurev1alpha1.HostAliasSpec{
				{Name: "cdn.example.com"},
			},
			StaticOrigins: []infrastructurev1alpha1.StaticOriginSpec{
				{Upstream: "origin-a.example", Port: 8080, Scheme: "Http"},
				{Upstream: "origin-b.example", Port: 8443, Scheme: "Https", HostHeader: "backend.example"},
			},
		},
		Status: infrastructurev1alpha1.ServiceStatus{Status: "Progressing"},
	}
	stale := &apisixv2.ApisixUpstream{ObjectMeta: metav1.ObjectMeta{
		Name: "edge-service-upstream-2", Namespace: service.Namespace,
	}}
	if err := controllerutil.SetControllerReference(service, stale, scheme); err != nil {
		t.Fatal(err)
	}
	unmanaged := &apisixv2.ApisixUpstream{ObjectMeta: metav1.ObjectMeta{
		Name: "unmanaged-upstream", Namespace: service.Namespace,
	}}

	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(service, stale, unmanaged).Build()
	reconciler := &ApacheApisixCacheReconciler{Client: k8sClient, Scheme: scheme}
	request := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(service)}
	if _, err := reconciler.Reconcile(ctx, request); err != nil {
		t.Fatal(err)
	}

	firstKey := client.ObjectKey{Namespace: service.Namespace, Name: "edge-service-upstream-0"}
	first := &apisixv2.ApisixUpstream{}
	if err := k8sClient.Get(ctx, firstKey, first); err != nil {
		t.Fatal(err)
	}
	if !metav1.IsControlledBy(first, service) {
		t.Fatal("expected generated upstream to be controlled by its Service")
	}
	if first.Spec.Scheme != "http" || len(first.Spec.ExternalNodes) != 1 ||
		first.Spec.ExternalNodes[0].Name != "origin-a.example" {
		t.Fatalf("unexpected first upstream spec: %+v", first.Spec)
	}

	secondKey := client.ObjectKey{Namespace: service.Namespace, Name: "edge-service-upstream-1"}
	second := &apisixv2.ApisixUpstream{}
	if err := k8sClient.Get(ctx, secondKey, second); err != nil {
		t.Fatal(err)
	}
	if second.Spec.Scheme != "https" || second.Spec.PassHost != "rewrite" ||
		second.Spec.UpstreamHost != "backend.example" {
		t.Fatalf("unexpected second upstream spec: %+v", second.Spec)
	}
	route := &apisixv2.ApisixRoute{}
	routeKey := client.ObjectKey{Namespace: service.Namespace, Name: service.Name}
	if err := k8sClient.Get(ctx, routeKey, route); err != nil {
		t.Fatal(err)
	}
	if !metav1.IsControlledBy(route, service) {
		t.Fatal("expected generated route to be controlled by its Service")
	}
	if route.Spec.IngressClassName != "apisix" || len(route.Spec.HTTP) != 1 {
		t.Fatalf("unexpected route spec: %+v", route.Spec)
	}
	httpRoute := route.Spec.HTTP[0]
	if len(httpRoute.Match.Paths) != 2 || httpRoute.Match.Paths[1] != "/images/*" ||
		len(httpRoute.Match.Hosts) != 2 || httpRoute.Match.Hosts[0] != "www.example.com" ||
		httpRoute.Match.Hosts[1] != "cdn.example.com" {
		t.Fatalf("unexpected route match: %+v", httpRoute.Match)
	}
	if len(httpRoute.Upstreams) != 2 ||
		httpRoute.Upstreams[0].Name != "edge-service-upstream-0" ||
		httpRoute.Upstreams[1].Name != "edge-service-upstream-1" ||
		len(httpRoute.Plugins) != 0 {
		t.Fatalf("unexpected route upstreams or plugins: %+v", httpRoute)
	}
	if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(stale), &apisixv2.ApisixUpstream{}); !apierrors.IsNotFound(err) {
		t.Fatal("stale controlled upstream was not deleted")
	}
	if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(unmanaged), &apisixv2.ApisixUpstream{}); err != nil {
		t.Fatalf("unmanaged upstream was deleted: %v", err)
	}

	currentService := &infrastructurev1alpha1.Service{}
	if err := k8sClient.Get(ctx, request.NamespacedName, currentService); err != nil {
		t.Fatal(err)
	}
	currentService.Spec.StaticOrigins = currentService.Spec.StaticOrigins[:1]
	currentService.Spec.StaticOrigins[0].Upstream = "updated-origin.example"
	currentService.Spec.Cache = "apisix-edge"
	currentService.Spec.Path.Paths = []string{"/updated/*"}
	if err := k8sClient.Update(ctx, currentService); err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.Reconcile(ctx, request); err != nil {
		t.Fatal(err)
	}

	if err := k8sClient.Get(ctx, firstKey, first); err != nil {
		t.Fatal(err)
	}
	if first.Spec.ExternalNodes[0].Name != "updated-origin.example" {
		t.Fatalf("upstream was not updated from Service spec: %+v", first.Spec.ExternalNodes)
	}
	if err := k8sClient.Get(ctx, secondKey, second); !apierrors.IsNotFound(err) {
		t.Fatal("upstream removed from Service list was not deleted")
	}
	if err := k8sClient.Get(ctx, routeKey, route); err != nil {
		t.Fatal(err)
	}
	if route.Spec.IngressClassName != "apisix" ||
		len(route.Spec.HTTP[0].Match.Paths) != 1 ||
		route.Spec.HTTP[0].Match.Paths[0] != "/updated/*" ||
		len(route.Spec.HTTP[0].Upstreams) != 1 ||
		route.Spec.HTTP[0].Upstreams[0].Name != "edge-service-upstream-0" {
		t.Fatalf("route was not updated from Service spec: %+v", route.Spec)
	}

	currentService.Spec.StaticOrigins = nil
	if err := k8sClient.Update(ctx, currentService); err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.Reconcile(ctx, request); err != nil {
		t.Fatal(err)
	}
	if err := k8sClient.Get(ctx, routeKey, route); !apierrors.IsNotFound(err) {
		t.Fatalf("route was not deleted when the origin list became empty: %v", err)
	}
}
