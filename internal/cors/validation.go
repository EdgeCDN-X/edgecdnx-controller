package cors

import (
	"strings"

	"github.com/EdgeCDN-X/edgecdnx-controller/api/v1alpha1"
	"k8s.io/apimachinery/pkg/util/validation/field"
)

func NormalizeList(value string) string {
	parts := strings.Split(value, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, ",")
}

func Validate(cors v1alpha1.CorsSpec) field.ErrorList {
	if !cors.AllowCredentials {
		return nil
	}

	path := field.NewPath("spec", "cors")
	var errs field.ErrorList
	origins := NormalizeList(cors.AllowOrigin)
	if origins == "" || origins == "*" {
		errs = append(errs, field.Invalid(path.Child("allowOrigin"), cors.AllowOrigin,
			"with credentials requires explicit allowOrigin and allowMethods (not *)"))
	}
	methods := NormalizeList(cors.AllowMethods)
	if methods == "" || methods == "*" {
		errs = append(errs, field.Invalid(path.Child("allowMethods"), cors.AllowMethods,
			"with credentials requires explicit allowOrigin and allowMethods (not *)"))
	}
	if NormalizeList(cors.AllowHeaders) == "*" {
		errs = append(errs, field.Invalid(path.Child("allowHeaders"), cors.AllowHeaders,
			"with credentials allowHeaders cannot be *"))
	}
	return errs
}
