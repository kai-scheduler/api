// Copyright 2026 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package v2alpha2

import (
	"context"
	"errors"
	"fmt"
	"strings"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/kai-scheduler/api/constants"
	"github.com/kai-scheduler/api/utilities/resources"
)

// SetupWebhookWithManager registers the Reservation validating webhook with mgr.
func (r *Reservation) SetupWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, r).
		WithValidator(&Reservation{}).
		Complete()
}

// ValidateCreate rejects Reservations the first version cannot place.
func (_ *Reservation) ValidateCreate(ctx context.Context, reservation *Reservation) (admission.Warnings, error) {
	if err := validateReservationSpec(&reservation.Spec); err != nil {
		log.FromContext(ctx).Info("Reservation spec validation failed",
			"namespace", reservation.Namespace, "name", reservation.Name, "error", err)
		return nil, err
	}
	return nil, nil
}

// ValidateUpdate has nothing to check: the CRD schema rejects any spec change.
func (_ *Reservation) ValidateUpdate(_ context.Context, _ *Reservation, _ *Reservation) (admission.Warnings, error) {
	return nil, nil
}

// ValidateDelete allows every deletion.
func (_ *Reservation) ValidateDelete(_ context.Context, _ *Reservation) (admission.Warnings, error) {
	return nil, nil
}

// validateReservationSpec rejects what the first version cannot place: Reservations without a
// holder, templates no pod could match, fractional and MIG GPUs, and resource claims.
func validateReservationSpec(spec *ReservationSpec) error {
	var errs []error
	if spec.PodGroupRef == nil {
		// Holders created on the Reservation's behalf are not supported yet.
		errs = append(errs, errors.New("podGroupRef is required"))
	}
	if spec.TTL != nil && spec.TTL.Duration < 0 {
		errs = append(errs, fmt.Errorf("ttl must not be negative, got %s", spec.TTL.Duration))
	}
	if _, err := metav1.LabelSelectorAsSelector(&spec.Consumers.PodSelector); err != nil {
		errs = append(errs, fmt.Errorf("consumers.podSelector: %w", err))
	}
	errs = append(errs, validateReservationTemplate(&spec.Template)...)
	return errors.Join(errs...)
}

func validateReservationTemplate(template *v1.PodTemplateSpec) []error {
	var errs []error
	pod := &v1.Pod{ObjectMeta: template.ObjectMeta, Spec: template.Spec}
	_, fractionLimit := template.Annotations[constants.GpuFractionLimit]
	_, memoryLimit := template.Annotations[constants.GpuMemoryLimit]
	if resources.RequestsGPUFraction(pod) || fractionLimit || memoryLimit {
		errs = append(errs, errors.New("template: fractional GPU reservations are not supported"))
	}
	if len(template.Spec.ResourceClaims) > 0 {
		errs = append(errs, errors.New("template.spec.resourceClaims: reservations with resource claims are not supported"))
	}
	if len(template.Spec.Containers) == 0 {
		return append(errs, errors.New("template.spec.containers: at least one container is required"))
	}

	requestsAnything := hasNonZero(template.Spec.Overhead)
	containers := append(append([]v1.Container{}, template.Spec.InitContainers...), template.Spec.Containers...)
	for _, container := range containers {
		errs = append(errs, validateContainerResources(&container)...)
		if hasNonZero(effectiveRequests(&container)) {
			requestsAnything = true
		}
	}
	if !requestsAnything {
		errs = append(errs, errors.New("template: at least one container must request a non-zero resource"))
	}
	return errs
}

// validateContainerResources applies the rules pod validation would, which the API server
// does not run on a template inside a custom resource.
func validateContainerResources(container *v1.Container) []error {
	var errs []error
	if len(container.Resources.Claims) > 0 {
		errs = append(errs, fmt.Errorf("container %s: reservations with resource claims are not supported", container.Name))
	}
	for name, quantity := range effectiveRequests(container) {
		if resources.IsMigResource(string(name)) || name == constants.NvidiaGpuMemory {
			errs = append(errs, fmt.Errorf("container %s: %s: partial-GPU reservations are not supported", container.Name, name))
			continue
		}
		if !isExtendedResource(name) {
			continue
		}
		if quantity.MilliValue()%1000 != 0 {
			errs = append(errs, fmt.Errorf("container %s: %s must be a whole number, got %s", container.Name, name, quantity.String()))
		}
		if limit, found := container.Resources.Limits[name]; found && !limit.Equal(quantity) {
			errs = append(errs, fmt.Errorf("container %s: %s request (%s) must equal its limit (%s)",
				container.Name, name, quantity.String(), limit.String()))
		}
	}
	return errs
}

// effectiveRequests returns the container's requests, defaulted from its limits as for a pod.
func effectiveRequests(container *v1.Container) v1.ResourceList {
	requests := v1.ResourceList{}
	for name, quantity := range container.Resources.Limits {
		requests[name] = quantity
	}
	for name, quantity := range container.Resources.Requests {
		requests[name] = quantity
	}
	return requests
}

func hasNonZero(list v1.ResourceList) bool {
	for _, quantity := range list {
		if !quantity.IsZero() {
			return true
		}
	}
	return false
}

// isExtendedResource reports whether name is a domain-qualified resource outside kubernetes.io.
func isExtendedResource(name v1.ResourceName) bool {
	domain, _, found := strings.Cut(string(name), "/")
	return found && domain != "kubernetes.io" && !strings.HasSuffix(domain, ".kubernetes.io") &&
		!strings.HasPrefix(string(name), v1.DefaultResourceRequestsPrefix)
}
