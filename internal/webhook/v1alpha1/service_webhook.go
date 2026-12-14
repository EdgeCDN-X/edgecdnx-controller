/*
This software is licensed with GNU AGPLv3.
Owner TboTech s.r.o., Slovakia
Part of EdgeCDN-X
*/

package v1alpha1

import (
	"context"
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/EdgeCDN-X/edgecdnx-controller/internal/cors"
	"github.com/EdgeCDN-X/edgecdnx-controller/internal/tenancy"
	"github.com/miekg/dns"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/EdgeCDN-X/edgecdnx-controller/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// nolint:unused
// log is for logging in this package.
var servicelog = logf.Log.WithName("service-resource")

// SetupServiceWebhookWithManager registers the webhook for Service in the manager.
func SetupServiceWebhookWithManager(mgr ctrl.Manager, blockedUpstreamTLDs []string, cachingReconcilerEnabled bool) error {

	return ctrl.NewWebhookManagedBy(mgr, &v1alpha1.Service{}).
		WithValidator(&ServiceCustomValidator{
			Client:                   mgr.GetClient(),
			BlockedUpstreamTLDs:      normaliseUpstreamTLDs(blockedUpstreamTLDs),
			CachingReconcilerEnabled: cachingReconcilerEnabled,
		}).
		Complete()
}

// TODO(user): EDIT THIS FILE!  THIS IS SCAFFOLDING FOR YOU TO OWN!

// TODO(user): change verbs to "verbs=create;update;delete" if you want to enable deletion validation.
// NOTE: The 'path' attribute must follow a specific pattern and should not be modified directly here.
// Modifying the path for an invalid path can cause API server errors; failing to locate the webhook.
// +kubebuilder:webhook:path=/validate-infrastructure-edgecdnx-com-v1alpha1-service,mutating=false,failurePolicy=fail,sideEffects=None,groups=infrastructure.edgecdnx.com,resources=services,verbs=create;update,versions=v1alpha1,name=vservice-v1alpha1.kb.io,admissionReviewVersions=v1

// ServiceCustomValidator struct is responsible for validating the Service resource
// when it is created, updated, or deleted.
//
// NOTE: The +kubebuilder:object:generate=false marker prevents controller-gen from generating DeepCopy methods,
// as this struct is used only for temporary operations and does not need to be deeply copied.
type ServiceCustomValidator struct {
	Client                   client.Client
	BlockedUpstreamTLDs      []string
	CachingReconcilerEnabled bool
}

func normaliseUpstreamTLDs(tlds []string) []string {
	normalizedTLDs := make([]string, 0, len(tlds))
	for _, tld := range tlds {
		normalizedTLD := strings.TrimSpace(strings.ToLower(tld))
		normalizedTLD = strings.TrimPrefix(normalizedTLD, ".")
		if normalizedTLD == "" {
			continue
		}
		normalizedTLDs = append(normalizedTLDs, normalizedTLD)
	}

	if len(normalizedTLDs) == 0 {
		return []string{}
	}

	return normalizedTLDs
}

func (v *ServiceCustomValidator) ValidateService(ctx context.Context, service *v1alpha1.Service) (admission.Warnings, error) {
	if !v.CachingReconcilerEnabled {
		return nil, fmt.Errorf("Service requires the cachingreconciler feature gate to be enabled")
	}
	if errs := cors.Validate(service.Spec.Cors); len(errs) > 0 {
		return nil, apierrors.NewInvalid(v1alpha1.SchemeGroupVersion.WithKind("Service").GroupKind(), service.Name, errs)
	}
	var delegationAliases []string
	for _, alias := range service.Spec.HostAliases {
		switch alias.TargetType {
		case "", "CNAME":
		case "DELEGATION":
			if !validDNSName(alias.Name, false) {
				return nil, fmt.Errorf("DELEGATION host alias %q must be a valid DNS name", alias.Name)
			}
			delegationAliases = append(delegationAliases, alias.Name)
		default:
			return nil, fmt.Errorf("host alias %q targetType must be CNAME or DELEGATION", alias.Name)
		}
	}
	if len(delegationAliases) != 0 {
		zones := &v1alpha1.ZoneList{}
		if err := v.Client.List(ctx, zones, client.InNamespace(service.Namespace)); err != nil {
			return nil, fmt.Errorf("failed to list zones for DELEGATION host aliases: %w", err)
		}
		for _, name := range delegationAliases {
			if !slices.ContainsFunc(zones.Items, func(zone v1alpha1.Zone) bool {
				return zone.DeletionTimestamp.IsZero() && tenancy.SameProject(service, &zone) &&
					validDNSName(zone.Spec.Zone, false) &&
					dns.IsSubDomain(dns.Fqdn(strings.ToLower(zone.Spec.Zone)), dns.Fqdn(strings.ToLower(name)))
			}) {
				return nil, fmt.Errorf("DELEGATION host alias %q must be covered by a zone in the service project", name)
			}
		}
	}

	services := &v1alpha1.ServiceList{}
	err := v.Client.List(ctx, services)
	if err != nil {
		return nil, fmt.Errorf("failed to list services: %w", err)
	}

	warnings := make([]string, 0)

	// Check for hostAlias or domain name duplicates
	for _, svc := range services.Items {
		if svc.Spec.Domain == service.Spec.Domain && (svc.Name != service.Name || svc.Namespace != service.Namespace) {
			// Do not validate against self
			warnings = append(warnings, fmt.Sprintf("domain %s is already used by Service %s/%s", service.Spec.Domain, svc.Namespace, svc.Name))
			return warnings, fmt.Errorf("domain %s is already used by Service %s/%s", service.Spec.Domain, svc.Namespace, svc.Name)
		}

		for _, hostAlias := range svc.Spec.HostAliases {
			// Validate against self too
			if slices.ContainsFunc(service.Spec.HostAliases, func(ha v1alpha1.HostAliasSpec) bool {
				if svc.Name == service.Name && svc.Namespace == service.Namespace {
					// Do not validate against self
					return false
				}
				return ha.Name == hostAlias.Name
			}) {
				warnings = append(warnings, fmt.Sprintf("hostAlias %s is already used by Service %s/%s", hostAlias.Name, svc.Namespace, svc.Name))
				return warnings, fmt.Errorf("hostAlias %s is already used by Service %s/%s", hostAlias.Name, svc.Namespace, svc.Name)
			}
		}
	}

	// Check if upstream configuration is valid
	if service.Spec.OriginType == "static" {
		if len(service.Spec.StaticOrigins) == 0 {
			return nil, fmt.Errorf("originType is set to static but no staticOrigins are defined")
		}

		for _, staticOrigin := range service.Spec.StaticOrigins {
			if staticOrigin.Upstream == "" {
				return nil, fmt.Errorf("static origin has an empty upstream")
			}

			if err := v.validateUpstreamConfiguration(staticOrigin.Upstream); err != nil {
				return nil, err
			}

			if staticOrigin.HostHeader != "" {
				if err := v.validateUpstreamConfiguration(staticOrigin.HostHeader); err != nil {
					return nil, fmt.Errorf("invalid hostHeader %q: %w", staticOrigin.HostHeader, err)
				}
			}
		}
	}

	return nil, nil
}

func (v *ServiceCustomValidator) validateUpstreamConfiguration(upstream string) error {
	trimmedUpstream := strings.TrimSpace(upstream)
	if trimmedUpstream == "" {
		return fmt.Errorf("static origin has an empty upstream")
	}

	ip := net.ParseIP(trimmedUpstream)
	if ip != nil {
		ipv4 := ip.To4()
		if ipv4 == nil {
			return fmt.Errorf("upstream %q must be a public IPv4 address or an FQDN", upstream)
		}

		if ip.IsPrivate() {
			return fmt.Errorf("upstream %q is a private IPv4 address, which is not allowed", upstream)
		}

		return nil
	}

	if !isFQDN(trimmedUpstream) {
		return fmt.Errorf("upstream %q must be a public IPv4 address or an FQDN", upstream)
	}

	normalizedHost := strings.TrimSuffix(strings.ToLower(trimmedUpstream), ".")
	for _, blockedTLD := range v.BlockedUpstreamTLDs {
		if strings.HasSuffix(normalizedHost, "."+blockedTLD) {
			return fmt.Errorf("upstream %q uses blocked top-level domain .%s", upstream, blockedTLD)
		}
	}

	return nil
}

func isFQDN(host string) bool {
	normalizedHost := strings.TrimSuffix(host, ".")
	if len(normalizedHost) == 0 || len(normalizedHost) > 253 {
		return false
	}

	labels := strings.Split(normalizedHost, ".")
	if len(labels) < 2 {
		return false
	}

	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}

		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}

		for _, character := range label {
			if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9') || character == '-' {
				continue
			}

			return false
		}
	}

	return true
}

// ValidateCreate implements webhook.CustomValidator so a webhook will be registered for the type Service.
func (v *ServiceCustomValidator) ValidateCreate(ctx context.Context, obj *v1alpha1.Service) (admission.Warnings, error) {
	servicelog.Info("Validation for Service upon creation", "name", obj.GetName())
	return v.ValidateService(ctx, obj)
}

// ValidateUpdate implements webhook.CustomValidator so a webhook will be registered for the type Service.
func (v *ServiceCustomValidator) ValidateUpdate(ctx context.Context, oldObj, newObj *v1alpha1.Service) (admission.Warnings, error) {
	servicelog.Info("Validation for Service upon update", "name", newObj.GetName())
	if slices.Contains(oldObj.Finalizers, tenancy.ServiceAllocationFinalizer) && oldObj.Spec.Domain != newObj.Spec.Domain {
		return nil, fmt.Errorf("an allocated service domain is immutable; create a replacement service to migrate")
	}
	return v.ValidateService(ctx, newObj)
}

// ValidateDelete implements webhook.CustomValidator so a webhook will be registered for the type Service.
func (v *ServiceCustomValidator) ValidateDelete(ctx context.Context, obj *v1alpha1.Service) (admission.Warnings, error) {
	servicelog.Info("Validation for Service upon deletion", "name", obj.GetName())
	return nil, nil
}
