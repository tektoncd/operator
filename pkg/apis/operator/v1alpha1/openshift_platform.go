/*
Copyright 2022 The Tekton Authors

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

type OpenShift struct {
	// PipelinesAsCode allows configuring PipelinesAsCode configurations
	// +optional
	PipelinesAsCode *PipelinesAsCode `json:"pipelinesAsCode,omitempty"`
	// SCC allows configuring security context constraints used by workloads
	// +optional
	SCC *SCC `json:"scc,omitempty"`
	// EnableCentralTLSConfig controls TLS configuration inheritance from the
	// cluster's APIServer TLS security profile. When enabled (the default),
	// TLS settings (minimum version, cipher suites, curve preferences) are
	// automatically derived from the cluster-wide security policy and injected
	// into Tekton component containers that support TLS configuration.
	// Set to false to opt out and manage TLS settings manually.
	// Default: true (opt-out)
	// +optional
	EnableCentralTLSConfig *bool `json:"enableCentralTLSConfig,omitempty"`

	// EnableMetricsMTLS controls whether Prometheus metrics endpoints use mTLS.
	// When enabled the operator:
	//   - annotates metric Services for automatic TLS certificate provisioning
	//     via the OpenShift service-serving-cert controller
	//   - renames the metrics port from "http-metrics" to "https-metrics"
	//   - mounts the serving-cert Secret and client-CA ConfigMap into Tekton pods
	//   - enforces client certificate verification (RequireAndVerifyClientCert)
	//
	// Requires the OpenShift Cluster Monitoring Operator (CMO) to be present,
	// because the client CA bundle is read from
	// kube-system/extension-apiserver-authentication.
	//
	// Default: false (opt-in). Set to true to activate metrics mTLS.
	// +optional
	EnableMetricsMTLS *bool `json:"enableMetricsMTLS,omitempty"`
	// ShipwrightBuild holds the customizable options for Shipwright Build component
	// +optional
	ShipwrightBuild *ShipwrightBuildConfig `json:"shipwrightBuild,omitempty"`

	// SharedResource holds the customizable options for Shared Resource component
	// +optional
	SharedResource *SharedResourceConfig `json:"sharedResource,omitempty"`
}

type SCC struct {
	// Default contains the default SCC that will be attached to the service
	// account used for workloads (`pipeline` SA by default) and defined in
	// PipelineProperties.OptionalPipelineProperties.DefaultServiceAccount
	// +optional
	Default string `json:"default,omitempty"`
	// MaxAllowed specifies the highest SCC that can be requested for in a
	// namespace or in the Default field.
	// +optional
	MaxAllowed string `json:"maxAllowed,omitempty"`
}
