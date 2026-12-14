/*
This software is licensed with GNU AGPLv3.
Owner TboTech s.r.o., Slovakia
Part of EdgeCDN-X
*/

package v1alpha1

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	infrastructurev1alpha1 "github.com/EdgeCDN-X/edgecdnx-controller/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	// TODO (user): Add any additional imports if needed
)

var _ = Describe("Service Webhook", func() {
	var (
		obj       *infrastructurev1alpha1.Service
		oldObj    *infrastructurev1alpha1.Service
		validator ServiceCustomValidator
	)

	BeforeEach(func() {
		obj = &infrastructurev1alpha1.Service{}
		oldObj = &infrastructurev1alpha1.Service{}
		validator = ServiceCustomValidator{}
		Expect(validator).NotTo(BeNil(), "Expected validator to be initialized")
		Expect(oldObj).NotTo(BeNil(), "Expected oldObj to be initialized")
		Expect(obj).NotTo(BeNil(), "Expected obj to be initialized")
		// TODO (user): Add any setup logic common to all tests
	})

	AfterEach(func() {
		// TODO (user): Add any teardown logic common to all tests
	})

	Context("When creating or updating Service under Validating Webhook", func() {
		It("rejects invalid credentialed CORS through Kubernetes admission", func() {
			const namespace = "cors-admission"
			Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}})).To(Succeed())
			project := &infrastructurev1alpha1.Project{ObjectMeta: metav1.ObjectMeta{Name: namespace, Namespace: namespace}}
			Expect(k8sClient.Create(ctx, project)).To(Succeed())
			service := &infrastructurev1alpha1.Service{
				ObjectMeta: metav1.ObjectMeta{Name: "service", Namespace: namespace},
				Spec: infrastructurev1alpha1.ServiceSpec{
					Project: &corev1.LocalObjectReference{Name: namespace},
					Cors:    infrastructurev1alpha1.CorsSpec{AllowCredentials: true, AllowMethods: "GET"},
				},
			}
			err := k8sClient.Create(ctx, service)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
			Expect(err.Error()).To(ContainSubstring("spec.cors.allowOrigin"))
			service.Spec.Cors.AllowOrigin = "https://example.com"
			Expect(k8sClient.Create(ctx, service)).To(Succeed())
			service.Spec.Cors.AllowMethods = " "
			err = k8sClient.Update(ctx, service)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
			Expect(err.Error()).To(ContainSubstring("spec.cors.allowMethods"))
			stored := &infrastructurev1alpha1.Service{}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(service), stored)).To(Succeed())
			Expect(strings.TrimSpace(stored.Spec.Cors.AllowMethods)).To(Equal("GET"))
		})
		// TODO (user): Add logic for validating webhooks
		// Example:
		// It("Should deny creation if a required field is missing", func() {
		//     By("simulating an invalid creation scenario")
		//     obj.SomeRequiredField = ""
		//     Expect(validator.ValidateCreate(ctx, obj)).Error().To(HaveOccurred())
		// })
		//
		// It("Should admit creation if all required fields are present", func() {
		//     By("simulating an invalid creation scenario")
		//     obj.SomeRequiredField = "valid_value"
		//     Expect(validator.ValidateCreate(ctx, obj)).To(BeNil())
		// })
		//
		// It("Should validate updates correctly", func() {
		//     By("simulating a valid update scenario")
		//     oldObj.SomeRequiredField = "updated_value"
		//     obj.SomeRequiredField = "updated_value"
		//     Expect(validator.ValidateUpdate(ctx, oldObj, obj)).To(BeNil())
		// })
	})

})
