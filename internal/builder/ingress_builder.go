package builder

import (
	"bytes"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"strings"
	"text/template"

	infrastructurev1alpha1 "github.com/EdgeCDN-X/edgecdnx-controller/api/v1alpha1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type IIngressBuilder interface {
	WithLabel(key string, value string)
	WithAnnotation(key string, value string)
	WithIngressClass(ingressClass string)
	WithRules(rules []networkingv1.IngressRule)
	WithAdditionalRules(rules []networkingv1.IngressRule)
	WithTls(tls []networkingv1.IngressTLS)
	WithAdditionalTLS(tls []networkingv1.IngressTLS)
	WithWaf(waf infrastructurev1alpha1.WafSpec)
	Build() (networkingv1.Ingress, string, error)
}

type CacheIngressBuilder struct {
	ingress networkingv1.Ingress
	config  CacheIngressBuilderConfig
}

type CacheIngressBuilderConfig struct {
	SecureUrlsEndpoint string
}

func (b *CacheIngressBuilder) WithLabel(key string, value string) {
	if b.ingress.Labels == nil {
		b.ingress.Labels = map[string]string{}
	}
	b.ingress.Labels[key] = value
}

func (b *CacheIngressBuilder) WithAnnotation(key string, value string) {
	if b.ingress.Annotations == nil {
		b.ingress.Annotations = map[string]string{}
	}
	b.ingress.Annotations[key] = value
}

func (b *CacheIngressBuilder) WithIngressClass(ingressClass string) {
	b.ingress.Spec.IngressClassName = &ingressClass
}

func (b *CacheIngressBuilder) WithTls(tls []networkingv1.IngressTLS) {
	b.ingress.Spec.TLS = tls
}

func (b *CacheIngressBuilder) WithAdditionalTLS(tls []networkingv1.IngressTLS) {
	b.ingress.Spec.TLS = append(b.ingress.Spec.TLS, tls...)
}

func (b *CacheIngressBuilder) Build() (networkingv1.Ingress, string, error) {

	marshalled, err := json.Marshal(b.ingress)
	if err != nil {
		return networkingv1.Ingress{}, "", err
	}
	hash := fmt.Sprintf("%x", md5.Sum(marshalled))

	b.WithAnnotation(ValuesHashAnnotation, hash)

	return b.ingress, hash, nil
}

func (b *CacheIngressBuilder) WithRules(rules []networkingv1.IngressRule) {
	b.ingress.Spec.Rules = rules
}

func (b *CacheIngressBuilder) WithAdditionalRules(rules []networkingv1.IngressRule) {
	b.ingress.Spec.Rules = append(b.ingress.Spec.Rules, rules...)
}

func (b *CacheIngressBuilder) WithWaf(waf infrastructurev1alpha1.WafSpec) {
	if (waf != infrastructurev1alpha1.WafSpec{}) && waf.Enabled {
		b.WithAnnotation("nginx.ingress.kubernetes.io/modsecurity-transaction-id", "$request_id")
		b.WithAnnotation("nginx.ingress.kubernetes.io/enable-owasp-core-rules", "true")
		b.WithAnnotation("nginx.ingress.kubernetes.io/modsecurity-snippet", `
			SecRuleEngine On
		`)
	} else {
		b.WithAnnotation("nginx.ingress.kubernetes.io/modsecurity-transaction-id", "")
		b.WithAnnotation("nginx.ingress.kubernetes.io/modsecurity-snippet", "SecRuleEngine Off")
	}
}

func (b *CacheIngressBuilder) WithService(service infrastructurev1alpha1.Service) {
	pathTypeImplementationSpecific := networkingv1.PathTypeImplementationSpecific
	serviceName := strings.ReplaceAll(service.Name, ".", "-")

	configSnippetTemplate := `
	{{- if and (eq .OriginType "static") (eq (index .StaticOrigins 0).Scheme "Https") }}
	proxy_ssl_name {{ (index .StaticOrigins 0).HostHeader }};
	proxy_ssl_server_name on;
	{{- end }}
	proxy_cache {{ .Cache }};
	proxy_cache_use_stale error timeout http_500 http_502 http_503 http_504;
	proxy_cache_background_update on;
	proxy_cache_revalidate on;
	proxy_cache_lock on;

	access_by_lua_block {

	{{- if .CacheKeySpec.QueryParams }}
		local h, err = ngx.req.get_uri_args()
		local allowed_query_params = { {{ range .CacheKeySpec.QueryParams }}"{{ . }}",{{ end }} }

		for k, v in pairs(h) do
			local found = false
			for _, allowed in ipairs(allowed_query_params) do
				if k == allowed then
					found = true
					break
				end
			end
			if not found then
				h[k] = nil
			end
		end
	{{- else }}
		local h = {}
	{{- end }}

		ngx.req.set_uri_args(h)
	}

	proxy_cache_key $proxy_host$uri$is_args$args{{ .PurgeSuffix }};
	add_header X-Cache-Key $proxy_host$uri$is_args$args{{ .PurgeSuffix }};
	add_header X-EX-Status $upstream_cache_status;
	`

	tmpl, err := template.New("nginxconfigsnippet").Parse(configSnippetTemplate)
	if err != nil {
		return
	}

	var configSnippet bytes.Buffer
	data := struct {
		infrastructurev1alpha1.ServiceSpec
		PurgeSuffix string
	}{ServiceSpec: service.Spec}
	if events := service.Spec.CachePurgeEvents; len(events) > 0 {
		data.PurgeSuffix = fmt.Sprintf(":purge:%d", events[len(events)-1].Identifier)
	}
	err = tmpl.Execute(&configSnippet, data)
	if err != nil {
		return
	}

	b.WithIngressClass(service.Spec.Cache)

	b.WithAnnotation("nginx.ingress.kubernetes.io/configuration-snippet", configSnippet.String())
	b.WithAnnotation("nginx.ingress.kubernetes.io/server-snippet", `
location /.edgecdnx/healthz {
	return 200 "OK";
}
	`)

	if service.Spec.Cors != (infrastructurev1alpha1.CorsSpec{}) {
		b.WithAnnotation("nginx.ingress.kubernetes.io/enable-cors", "true")

		if service.Spec.Cors.AllowMethods != "" {
			b.WithAnnotation("nginx.ingress.kubernetes.io/cors-allow-methods", service.Spec.Cors.AllowMethods)
		}

		if service.Spec.Cors.AllowOrigin != "" {
			b.WithAnnotation("nginx.ingress.kubernetes.io/cors-allow-origin", service.Spec.Cors.AllowOrigin)
		}

		if service.Spec.Cors.AllowHeaders != "" {
			b.WithAnnotation("nginx.ingress.kubernetes.io/cors-allow-headers", service.Spec.Cors.AllowHeaders)
		}

		b.WithAnnotation("nginx.ingress.kubernetes.io/cors-allow-credentials", fmt.Sprintf("%t", service.Spec.Cors.AllowCredentials))
	}

	b.WithAnnotation("nginx.ingress.kubernetes.io/force-ssl-redirect", "true")

	if service.Spec.Certificate.Crt != "" && service.Spec.Certificate.Key != "" {
		b.WithTls([]networkingv1.IngressTLS{
			{
				Hosts:      []string{service.Spec.Domain},
				SecretName: service.Name + "-tls",
			},
		})

		for _, alias := range service.Spec.HostAliases {
			b.WithAdditionalTLS([]networkingv1.IngressTLS{
				{
					Hosts:      []string{alias.Name},
					SecretName: service.Name + "-tls",
				},
			})
		}
	}

	if len(service.Spec.SecureKeys) > 0 {
		b.WithAnnotation("nginx.ingress.kubernetes.io/auth-url", b.config.SecureUrlsEndpoint)
	}

	if service.Spec.MirrorSpec.URL != "" {
		b.WithAnnotation("nginx.ingress.kubernetes.io/mirror-target", fmt.Sprintf(`%s$request_uri`, service.Spec.MirrorSpec.URL))
		if service.Spec.MirrorSpec.HostHeader != "" {
			b.WithAnnotation("nginx.ingress.kubernetes.io/mirror-host", service.Spec.MirrorSpec.HostHeader)
		}
	}

	if service.Spec.OriginType == infrastructurev1alpha1.OriginTypeStatic {
		b.WithAnnotation("nginx.ingress.kubernetes.io/backend-protocol", strings.ToUpper(service.Spec.StaticOrigins[0].Scheme))
		b.WithAnnotation("nginx.ingress.kubernetes.io/upstream-vhost", service.Spec.StaticOrigins[0].HostHeader)

		if service.Spec.Path.Rewrite != "" {
			b.WithAnnotation("nginx.ingress.kubernetes.io/use-regex", "true")
			b.WithAnnotation("nginx.ingress.kubernetes.io/rewrite-target", service.Spec.Path.Rewrite)
		}

		paths := make([]networkingv1.HTTPIngressPath, 0)

		if len(service.Spec.Path.Paths) == 0 {
			paths = append(paths, networkingv1.HTTPIngressPath{
				Path:     "/",
				PathType: &pathTypeImplementationSpecific,
				Backend: networkingv1.IngressBackend{
					Service: &networkingv1.IngressServiceBackend{
						Name: serviceName,
						Port: networkingv1.ServiceBackendPort{
							Number: int32(service.Spec.StaticOrigins[0].Port),
						},
					},
				},
			})
		} else {
			for _, path := range service.Spec.Path.Paths {
				paths = append(paths, networkingv1.HTTPIngressPath{
					Path:     path,
					PathType: &pathTypeImplementationSpecific,
					Backend: networkingv1.IngressBackend{
						Service: &networkingv1.IngressServiceBackend{
							Name: serviceName,
							Port: networkingv1.ServiceBackendPort{
								Number: int32(service.Spec.StaticOrigins[0].Port),
							},
						},
					},
				})
			}
		}

		ingressRuleValue := &networkingv1.HTTPIngressRuleValue{
			Paths: paths,
		}

		b.WithRules([]networkingv1.IngressRule{
			{
				Host: service.Spec.Domain,
				IngressRuleValue: networkingv1.IngressRuleValue{
					HTTP: ingressRuleValue,
				},
			},
		})

		for _, alias := range service.Spec.HostAliases {
			b.WithAdditionalRules([]networkingv1.IngressRule{
				{
					Host: alias.Name,
					IngressRuleValue: networkingv1.IngressRuleValue{
						HTTP: ingressRuleValue,
					},
				},
			})
		}
	}

	if service.Spec.OriginType == infrastructurev1alpha1.OriginTypeS3 {

		ingressRuleValue := &networkingv1.HTTPIngressRuleValue{
			Paths: []networkingv1.HTTPIngressPath{
				{
					Path:     "/",
					PathType: &pathTypeImplementationSpecific,
					Backend: networkingv1.IngressBackend{
						Service: &networkingv1.IngressServiceBackend{
							Name: serviceName,
							Port: networkingv1.ServiceBackendPort{
								Number: int32(80),
							},
						},
					},
				},
			},
		}

		b.WithRules([]networkingv1.IngressRule{
			{
				Host: service.Spec.Domain,
				IngressRuleValue: networkingv1.IngressRuleValue{
					HTTP: ingressRuleValue,
				},
			},
		})

		for _, alias := range service.Spec.HostAliases {
			b.WithAdditionalRules([]networkingv1.IngressRule{
				{
					Host: alias.Name,
					IngressRuleValue: networkingv1.IngressRuleValue{
						HTTP: ingressRuleValue,
					},
				},
			})
		}
	}

	b.WithWaf(service.Spec.Waf)
}

func NewCacheIngressBuilder(name string, namespace string, config CacheIngressBuilderConfig) *CacheIngressBuilder {
	return &CacheIngressBuilder{
		ingress: networkingv1.Ingress{
			TypeMeta: metav1.TypeMeta{
				APIVersion: networkingv1.SchemeGroupVersion.String(),
				Kind:       "Ingress",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: namespace,
			},
			Spec: networkingv1.IngressSpec{
				Rules: []networkingv1.IngressRule{},
			},
		},
		config: config,
	}
}
