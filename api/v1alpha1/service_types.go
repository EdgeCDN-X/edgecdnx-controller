/*
This software is licensed with GNU AGPLv3.
Owner TboTech s.r.o., Slovakia
Part of EdgeCDN-X
*/

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type StaticOriginSpec struct {
	// Specifies the Upsteram URL for the static origin
	Upstream string `json:"upstream,omitempty"`
	// Specifies the port for the static origin
	Port int `json:"port,omitempty"`
	// Specifies the Host Header to be used for the static origin
	HostHeader string `json:"hostHeader,omitempty"`
	// Specifies the Scheme for the static origin
	// +kubebuilder:validation:Enum=Http;Https
	Scheme string `json:"scheme,omitempty"`
}

type S3OriginSpec struct {
	// Specifies the S3 Bucket Signature version for the origin
	// +kubebuilder:validation:Enum=2;4
	AwsSigsVersion int `json:"awsSigsVersion"`
	// Specifies the Access Key ID for the private s3 origin
	S3AccessKeyId string `json:"s3AccessKeyId"`
	// Specifies the Secret Access Key for the private s3 origin
	S3SecretKey string `json:"s3SecretKey"`

	// Specifies the S3 Bucket Name for the private s3 origin
	S3BucketName string `json:"s3BucketName"`
	// Specifies the S3 Region for the private s3 origin
	S3Region string `json:"s3Region"`

	// Specifies the S3 Server for the private s3 origin
	S3Server string `json:"s3Server,omitempty"`
	// Specifies the S3 Server Protocol for the private s3 origin
	S3ServerProto string `json:"s3ServerProto,omitempty"`
	// Specifies the S3 Server Port for the private s3 origin
	S3ServerPort int `json:"s3ServerPort,omitempty"`
	// Specifies the S3 Server Style for the private s3 origin
	// +kubebuilder:validation:Enum=virtual;path
	S3Style string `json:"s3Style,omitempty"`
}

type CustomerSpec struct {
	// Specifies the customer name. Only informational
	Name string `json:"name,omitempty"`
	// Specifies the customer Id. Only informational
	Id int `json:"id,omitempty"`
}

type CertificateSpec struct {
	// Specifies the Certificate Object Reference
	CertificateRef string `json:"certificateRef,omitempty"`
	// Specifies the Secret Object Reference for the certificate
	SecretRef string `json:"secretRef,omitempty"`
	// Specifies the Certificate as an inline object
	Crt string `json:"crt,omitempty"`
	// Specifies the Key as an inline object
	Key string `json:"key,omitempty"`
}

type SecureKeySpec struct {
	// Specifies the name of the Secure Key for URL Signatures
	Name string `json:"name,omitempty"`
	// Specifies the value of the Secure Key for URL Signatures
	// +kubebuilder:validation:MinLength=32
	// +kubebuilder:validation:MaxLength=32
	Value string `json:"value,omitempty"`
	// Specifies the creation time of the Secure Key
	CreatedAt metav1.Time `json:"createdAt"`
}

type SecureURLSpec struct {
	// Disable prefix signatures and session cookies.
	DisablePrefixes bool `json:"disablePrefixes,omitempty"`
	// Require signed URLs and cookies to match the client IP.
	BindClientIP bool `json:"bindClientIP,omitempty"`
}

type CacheKeySpec struct {
	// Specifies the list of Query parameters which alter the caching key. If empty, query parameters are not used in the cache key
	// +listType=set
	QueryParams []string `json:"queryParams,omitempty"`
	// Specifies the list of Headers which alter the caching key. If empty, headers are not used in the cache key
	// +listType=set
	Headers []string `json:"headers,omitempty"`
}

type CachePurgeEvent struct {
	// Identifier is the monotonically increasing purge generation for the service.
	// +kubebuilder:validation:Minimum=1
	Identifier int64 `json:"identifier"`
	// Event describes the kind of purge request.
	Event string `json:"event"`
	// Description provides additional context for the request.
	Description string `json:"description,omitempty"`
	// Date is the time the purge was requested.
	Date metav1.Time `json:"date"`
}

type WafSpec struct {
	Enabled bool `json:"enabled,omitempty"`
}

type CorsSpec struct {
	// Comma-separated list of allowed methods
	AllowMethods string `json:"allowMethods,omitempty"`
	// Comma-separated list of allowed origins
	AllowOrigin string `json:"allowOrigin,omitempty"`
	// Comma-separated list of allowed request headers
	AllowHeaders string `json:"allowHeaders,omitempty"`
	// Enables or disables credential sharing
	AllowCredentials bool `json:"allowCredentials,omitempty"`
}

type HostAliasSpec struct {
	// Host Alias Name
	Name string `json:"name"`
	// If SSL Certificate is provided by the user, it will be stored here
	Certificate CertificateSpec `json:"certificate,omitempty"`
	// TargetType selects external CNAME setup or a delegated zone owned by the service project.
	// An omitted value preserves legacy host-alias behavior.
	// +kubebuilder:validation:Enum="";CNAME;DELEGATION
	TargetType string `json:"targetType,omitempty"`
}

type MirrorSpec struct {
	// Specifies the Mirror URL for the service
	URL string `json:"url,omitempty"`
	// Specifies the Mirror Host Header for the service
	HostHeader string `json:"hostHeader,omitempty"`
}

type PathRewriteRule struct {
	// Regular expression matched against the request URI path.
	// +kubebuilder:validation:MinLength=1
	Pattern string `json:"pattern"`
	// Replacement URI path; capture groups can be referenced as $1, $2, etc.
	Replacement string `json:"replacement"`
}

type PathSpec struct {
	// Specifies the Path for the ingres rule. If not set, defaults to /
	Paths []string `json:"paths,omitempty"`
	// If not null, rewrite engine is enabled for the rule
	Rewrite string `json:"rewrite,omitempty"`
	// Ordered rewrite rules. The first matching pattern takes precedence.
	// +listType=atomic
	Rewrites []PathRewriteRule `json:"rewrites,omitempty"`
}

// ServiceSpec defines the desired state of Service.
type ServiceSpec struct {
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:XValidation:rule="has(self.name) && self.name != ''",message="project name is required"
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="project is immutable"
	Project *corev1.LocalObjectReference `json:"project"`

	// Service Name. Descriptive name for the service
	Name string `json:"name,omitempty"`
	// FQDN for the service
	Domain string `json:"domain,omitempty"`
	// SSL Certificate for the service
	Certificate CertificateSpec `json:"certificate"`
	// Defines the Origin type for the service. s3 or static
	// +kubebuilder:validation:Enum=s3;static
	OriginType string `json:"originType,omitempty"`
	// Defines the specs of the origin if a static origin is used
	StaticOrigins []StaticOriginSpec `json:"staticOrigins,omitempty"`
	// Defines the specs of the origin if an S3 origin is used
	S3OriginSpec []S3OriginSpec `json:"s3OriginSpec,omitempty"`
	// Defines the secure keys for the service. Max 2 items for key rotation
	// +kubebuilder:validation:MinItems=0
	// +kubebuilder:validation:MaxItems=2
	SecureKeys []SecureKeySpec `json:"secureKeys,omitempty"`
	// APISIX secure URL authentication settings.
	SecureURL SecureURLSpec `json:"secureURL,omitempty"`
	// Defines the customer details for the service
	// Deprecated: This field may be removed in future versions. Customer details are stored in Annotations
	Customer CustomerSpec `json:"customer"`
	// Specifies which cache to use for the service
	// Deprecated: This field may be removed in future versions. Target node selectors are stored in RouteSelectors
	Cache string `json:"cache,omitempty"`
	// Specifies the cache key modifiers for the service
	CacheKeySpec CacheKeySpec `json:"cacheKey"`
	// CachePurgeEvents is an ordered history of purge requests, oldest first.
	// The last event's identifier selects the current cache generation.
	// +listType=atomic
	CachePurgeEvents []CachePurgeEvent `json:"cachePurgeEvents,omitempty"`

	// Specifies the Mirror configuration for the service
	MirrorSpec MirrorSpec `json:"mirror,omitempty"`

	// Host Aliases for the service
	// +kubebuilder:validation:MaxItems=10
	HostAliases []HostAliasSpec `json:"hostAliases,omitempty"`

	// WAF configuration
	Waf WafSpec `json:"waf"`

	// CORS configuration for the generated ingress. When unset, CORS annotations are not configured.
	Cors CorsSpec `json:"cors,omitempty"`

	// Path Configuration. If not set defaults to /
	Path PathSpec `json:"path,omitempty"`

	// RouteSelector
	RouteSelector *metav1.LabelSelector `json:"routeSelector,omitempty"`
}

// ServiceStatus defines the observed state of Service.
type ServiceStatus struct {
	// +kubebuilder:validation:Enum=Healthy;Progressing;Degraded
	Status string `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:object:generate=true
// +kubebuilder:printcolumn:name="Domain",type="string",JSONPath=".spec.domain"
// +kubebuilder:printcolumn:name="Status",type="string",JSONPath=".status.status"
// +kubebuilder:printcolumn:name="OriginType",type="string",JSONPath=".spec.originType"
// +kubebuilder:printcolumn:name="WafEnabled",type="string",JSONPath=".spec.waf.enabled"
// +kubebuilder:printcolumn:name="Upstream",type="string",JSONPath=".spec.staticOrigins[0].upstream"
// +kubebuilder:printcolumn:name="HostAliases",type="string",JSONPath=".spec.hostAliases[*].name"
// Service is the Schema for the services API.
type Service struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// +kubebuilder:validation:Required
	Spec   ServiceSpec   `json:"spec,omitempty"`
	Status ServiceStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:object:generate=true
// ServiceList contains a list of Service.
type ServiceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Service `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Service{}, &ServiceList{})
}

const OriginTypeStatic = "static"
const OriginTypeS3 = "s3"
