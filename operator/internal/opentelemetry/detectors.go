/*
Copyright © contributors to CloudNativePG, established as
CloudNativePG a Series of LF Projects, LLC.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.

SPDX-License-Identifier: Apache-2.0
*/

package opentelemetry

import (
	"context"
	"errors"
	"fmt"

	"go.opentelemetry.io/contrib/detectors/aws/ec2/v2"
	"go.opentelemetry.io/contrib/detectors/aws/ecs"
	"go.opentelemetry.io/contrib/detectors/aws/eks"
	"go.opentelemetry.io/contrib/detectors/aws/elasticbeanstalk"
	"go.opentelemetry.io/contrib/detectors/aws/lambda"
	"go.opentelemetry.io/contrib/detectors/azure/azurecontainerapps"
	"go.opentelemetry.io/contrib/detectors/azure/azurevm"
	"go.opentelemetry.io/contrib/detectors/docker"
	"go.opentelemetry.io/contrib/detectors/gcp"
	"go.opentelemetry.io/contrib/detectors/hetzner"
	"go.opentelemetry.io/contrib/detectors/ibmcloud/vpc"
	"go.opentelemetry.io/contrib/detectors/k8sapi"
	"go.opentelemetry.io/contrib/detectors/kubeadm"
	"go.opentelemetry.io/contrib/detectors/openshift"
	"go.opentelemetry.io/contrib/detectors/vultr"
	"go.opentelemetry.io/otel/sdk/resource"
)

// ErrUnknownDetector is returned when OTEL_RESOURCE_DETECTORS names a
// detector that is not in detectorRegistry.
var ErrUnknownDetector = errors.New("unknown resource detector")

// optionDetector returns a detector factory for a built-in SDK resource option.
func optionDetector(opt resource.Option) func() resource.Detector {
	return func() resource.Detector { return optDetector{opt} }
}

// optDetector adapts a resource.Option to a resource.Detector.
type optDetector struct{ opt resource.Option }

// Detect implements resource.Detector.
func (d optDetector) Detect(ctx context.Context) (*resource.Resource, error) {
	return resource.New(ctx, d.opt)
}

// detectorRegistry maps the names accepted in OTEL_RESOURCE_DETECTORS to the
// detectors. Only detectors whose dependencies are allowed by the CNCF
// third-party license policy are listed: do not import a detector module
// without checking the licenses of its dependency tree.
//
//nolint:gochecknoglobals
var detectorRegistry = map[string]func() resource.Detector{
	"aws.ec2":              ec2.NewResourceDetector,
	"aws.ecs":              ecs.NewResourceDetector,
	"aws.eks":              eks.NewResourceDetector,
	"aws.lambda":           lambda.NewResourceDetector,
	"aws.elasticbeanstalk": func() resource.Detector { return elasticbeanstalk.NewResourceDetector() },

	"azure.container_apps": func() resource.Detector { return azurecontainerapps.NewResourceDetector() },
	"azure.vm":             func() resource.Detector { return azurevm.New() },

	"gcp":          gcp.NewDetector,
	"hetzner":      func() resource.Detector { return hetzner.NewResourceDetector() },
	"ibmcloud.vpc": func() resource.Detector { return vpc.NewResourceDetector() },
	"vultr":        func() resource.Detector { return vultr.NewResourceDetector() },

	"k8sapi":    func() resource.Detector { return k8sapi.NewResourceDetector() },
	"kubeadm":   func() resource.Detector { return kubeadm.NewResourceDetector() },
	"openshift": func() resource.Detector { return openshift.NewResourceDetector() },
	"docker":    func() resource.Detector { return docker.NewResourceDetector() },

	"host":           optionDetector(resource.WithHost()),
	"host.id":        optionDetector(resource.WithHostID()),
	"telemetry.sdk":  optionDetector(resource.WithTelemetrySDK()),
	"os.type":        optionDetector(resource.WithOSType()),
	"os.description": optionDetector(resource.WithOSDescription()),

	"process.pid":                 optionDetector(resource.WithProcessPID()),
	"process.executable.name":     optionDetector(resource.WithProcessExecutableName()),
	"process.executable.path":     optionDetector(resource.WithProcessExecutablePath()),
	"process.command.args":        optionDetector(resource.WithProcessCommandArgs()),
	"process.owner":               optionDetector(resource.WithProcessOwner()),
	"process.runtime.name":        optionDetector(resource.WithProcessRuntimeName()),
	"process.runtime.version":     optionDetector(resource.WithProcessRuntimeVersion()),
	"process.runtime.description": optionDetector(resource.WithProcessRuntimeDescription()),

	"container": optionDetector(resource.WithContainer()),
}

// buildDetectors returns the detectors for the given names. Every unknown
// name is reported in the returned error, wrapping ErrUnknownDetector.
func buildDetectors(names []string) ([]resource.Detector, error) {
	detectors := make([]resource.Detector, 0, len(names))
	var err error
	for _, name := range names {
		factory, ok := detectorRegistry[name]
		if !ok {
			err = errors.Join(err, fmt.Errorf("%w: %s", ErrUnknownDetector, name))
			continue
		}
		detectors = append(detectors, factory())
	}

	return detectors, err
}
