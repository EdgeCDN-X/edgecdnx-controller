package caching

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	api "github.com/EdgeCDN-X/edgecdnx-controller/api/v1alpha1"
	apisixv2 "github.com/apache/apisix-ingress-controller/api/v2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func testS3Origin() api.S3OriginSpec {
	return api.S3OriginSpec{
		AwsSigsVersion: 4, S3AccessKeyId: "access", S3SecretKey: "secret",
		S3BucketName: "bucket", S3Region: "us-east-1",
		S3Server: "storage.example", S3ServerProto: "Http", S3ServerPort: 9000, S3Style: "path",
	}
}

func TestAPISIXS3Origin(t *testing.T) {
	origin := testS3Origin()
	upstream, cfg, err := apisixS3Origin([]api.S3OriginSpec{origin})
	if err != nil {
		t.Fatal(err)
	}
	if upstream.Upstream != "storage.example" || upstream.HostHeader != "storage.example:9000" ||
		upstream.Scheme != "http" || upstream.Port != 9000 || cfg["host"] != upstream.HostHeader {
		t.Fatalf("unexpected path-style upstream: %+v", upstream)
	}
	origin.S3Style = "virtual"
	origin.S3ServerProto = ""
	origin.S3ServerPort = 0
	upstream, cfg, err = apisixS3Origin([]api.S3OriginSpec{origin})
	if err != nil {
		t.Fatal(err)
	}
	if upstream.Upstream != "bucket.storage.example" || upstream.HostHeader != upstream.Upstream ||
		upstream.Scheme != "https" || upstream.Port != 443 || cfg["host"] != upstream.HostHeader {
		t.Fatalf("unexpected virtual-host upstream: %+v", upstream)
	}

	for _, invalid := range []api.S3OriginSpec{
		{AwsSigsVersion: 2},
		func() api.S3OriginSpec { v := testS3Origin(); v.S3SecretKey = ""; return v }(),
		func() api.S3OriginSpec { v := testS3Origin(); v.S3Server = "storage.example:9000"; return v }(),
		func() api.S3OriginSpec { v := testS3Origin(); v.S3ServerPort = -1; return v }(),
		func() api.S3OriginSpec { v := testS3Origin(); v.S3Style = "other"; return v }(),
	} {
		if _, _, err := apisixS3Origin([]api.S3OriginSpec{invalid}); err == nil {
			t.Error("accepted invalid S3 origin")
		}
	}
	if _, _, err := apisixS3Origin([]api.S3OriginSpec{origin, origin}); err == nil {
		t.Error("accepted multiple S3 origins")
	}
}

func TestAPISIXS3RouteAndUpstream(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{api.AddToScheme, apisixv2.AddToScheme, corev1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	service := &api.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "s3-test", Namespace: "tenant"},
		Spec: api.ServiceSpec{
			OriginType: api.OriginTypeS3, S3OriginSpec: []api.S3OriginSpec{testS3Origin()},
			Cache: "apisix", Domain: "cdn.example",
		},
		Status: api.ServiceStatus{Status: "Progressing"},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(service).WithObjects(service).Build()
	r := &ApacheApisixCacheReconciler{Client: k8sClient, Scheme: scheme}
	if err := r.reconcileUpstreams(ctx, service); err != nil {
		t.Fatal(err)
	}
	if err := r.reconcileRoute(ctx, service); err != nil {
		t.Fatal(err)
	}
	upstream := &apisixv2.ApisixUpstream{}
	if err := k8sClient.Get(ctx, client.ObjectKey{Namespace: service.Namespace, Name: "s3-test-upstream-0"}, upstream); err != nil {
		t.Fatal(err)
	}
	if upstream.Spec.ExternalNodes[0].Name != "storage.example" ||
		upstream.Spec.UpstreamHost != "storage.example:9000" || upstream.Spec.PassHost != "rewrite" {
		t.Fatalf("unexpected upstream: %+v", upstream.Spec)
	}
	route := &apisixv2.ApisixRoute{}
	key := client.ObjectKeyFromObject(service)
	checkRoute := func() []string {
		t.Helper()
		if err := k8sClient.Get(ctx, key, route); err != nil {
			t.Fatal(err)
		}
		plugins := make(map[string]apisixv2.ApisixRoutePlugin)
		for _, plugin := range route.Spec.HTTP[0].Plugins {
			plugins[plugin.Name] = plugin
		}
		for _, name := range []string{"s3-gateway", "response-rewrite", "proxy-cache", "query-param-filter"} {
			if !plugins[name].Enable {
				t.Fatalf("missing or disabled %s plugin", name)
			}
		}
		var config struct {
			Conf map[string]string `json:"conf"`
		}
		if err := json.Unmarshal(plugins["s3-gateway"].Config.Raw, &config); err != nil {
			t.Fatal(err)
		}
		if config.Conf["bucket"] != service.Spec.S3OriginSpec[0].S3BucketName ||
			config.Conf["host"] != "storage.example:9000" || config.Conf["secret_key"] != "secret" {
			t.Fatal("incorrect S3 plugin configuration")
		}
		var cache struct {
			Keys []string `json:"cache_key"`
		}
		if err := json.Unmarshal(plugins["proxy-cache"].Config.Raw, &cache); err != nil {
			t.Fatal(err)
		}
		return cache.Keys
	}
	keys := checkRoute()
	if len(keys) < 3 || keys[2] != "$upstream_uri" {
		t.Fatal("S3 cache must use the forwarded object path")
	}
	service.Spec.S3OriginSpec[0].S3BucketName = "another-bucket"
	if err := r.reconcileRoute(ctx, service); err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(keys, checkRoute()) {
		t.Fatal("cache key did not change when bucket changed")
	}

	updated := &api.Service{}
	if err := k8sClient.Get(ctx, key, updated); err != nil {
		t.Fatal(err)
	}
	updated.Spec.S3OriginSpec[0].AwsSigsVersion = 2
	if err := k8sClient.Update(ctx, updated); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err == nil || !strings.Contains(err.Error(), "version 4") {
		t.Fatalf("expected SigV2 to be rejected, got %v", err)
	}
	if err := k8sClient.Get(ctx, key, route); !apierrors.IsNotFound(err) {
		t.Fatalf("invalid S3 configuration left a route active: %v", err)
	}
}
