package caching

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	infrastructurev1alpha1 "github.com/EdgeCDN-X/edgecdnx-controller/api/v1alpha1"
	"k8s.io/apimachinery/pkg/util/validation"
)

func apisixS3Origin(origins []infrastructurev1alpha1.S3OriginSpec) (infrastructurev1alpha1.StaticOriginSpec, map[string]string, error) {
	var upstream infrastructurev1alpha1.StaticOriginSpec
	if len(origins) != 1 {
		return upstream, nil, fmt.Errorf("APISIX S3 requires exactly one origin")
	}
	origin := origins[0]
	if origin.AwsSigsVersion != 4 {
		return upstream, nil, fmt.Errorf("APISIX S3 requires signature version 4")
	}
	if origin.S3AccessKeyId == "" || origin.S3SecretKey == "" || origin.S3BucketName == "" || origin.S3Region == "" {
		return upstream, nil, fmt.Errorf("APISIX S3 requires an access key, secret key, bucket and region")
	}
	if strings.ContainsAny(origin.S3BucketName, "/?# \t\r\n") ||
		strings.ContainsAny(origin.S3Region, "/ \t\r\n") ||
		strings.ContainsAny(origin.S3AccessKeyId, "/ \t\r\n") {
		return upstream, nil, fmt.Errorf("invalid APISIX S3 bucket, region or access key")
	}
	server := strings.ToLower(origin.S3Server)
	if len(validation.IsDNS1123Subdomain(server)) != 0 {
		return upstream, nil, fmt.Errorf("APISIX S3 server must be a DNS hostname without a port")
	}
	scheme := strings.ToLower(origin.S3ServerProto)
	if scheme == "" {
		scheme = "https"
	}
	if scheme != "http" && scheme != "https" {
		return upstream, nil, fmt.Errorf("APISIX S3 protocol must be http or https")
	}
	port := origin.S3ServerPort
	if port == 0 {
		if scheme == "https" {
			port = 443
		} else {
			port = 80
		}
	}
	if port < 1 || port > 65535 {
		return upstream, nil, fmt.Errorf("invalid APISIX S3 port")
	}
	style := origin.S3Style
	if style == "" {
		style = "virtual"
	}
	if style != "path" && style != "virtual" {
		return upstream, nil, fmt.Errorf("APISIX S3 style must be path or virtual")
	}
	host := server
	if style == "virtual" {
		host = origin.S3BucketName + "." + server
		if len(validation.IsDNS1123Subdomain(host)) != 0 {
			return upstream, nil, fmt.Errorf("invalid APISIX S3 virtual-host bucket or server")
		}
	}
	hostHeader := host
	if scheme == "http" && port != 80 || scheme == "https" && port != 443 {
		hostHeader = net.JoinHostPort(host, strconv.Itoa(port))
	}
	upstream = infrastructurev1alpha1.StaticOriginSpec{
		Upstream: host, Port: port, Scheme: scheme, HostHeader: hostHeader,
	}
	return upstream, map[string]string{
		"access_key": origin.S3AccessKeyId,
		"secret_key": origin.S3SecretKey,
		"bucket":     origin.S3BucketName,
		"region":     origin.S3Region,
		"host":       hostHeader,
		"style":      style,
	}, nil
}
