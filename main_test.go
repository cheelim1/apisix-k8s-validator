package main

import (
	"fmt"
	"os"
	"testing"

	apisix "github.com/apache/apisix-ingress-controller/pkg/kube/apisix/apis/config/v2"
	v1 "k8s.io/api/admission/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamic "k8s.io/client-go/dynamic/fake"
	"sigs.k8s.io/yaml"
)

type Case struct {
	name  string
	valid bool
}

func TestHandleAdmissionReview(t *testing.T) {
	cases := []Case{
		{"create", true},
		{"update", true},
		{"delete", true},
		{"create-same-path-different-host", true},
		{"create-same-path-different-ingress-class", true},
		{"create-conflict-path", false},
		{"update-conflict-path", false},
		{"create-conflict-path-wildcard-1", false},
		{"create-conflict-path-wildcard-2", false},
		{"create-missing-ingress-class", false},
		{"update-different-ingress-class", false},
		{"create-conflict-path-no-hosts", false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			route1, err := newUnstructuredFromJSON("testdata/apisix-routes/route-1.yaml")
			if err != nil {
				t.Error(err)
			}

			route2, err := newUnstructuredFromJSON("testdata/apisix-routes/route-2.yaml")
			if err != nil {
				t.Error(err)
			}

			scheme := runtime.NewScheme()
			dynamicClient := dynamic.NewSimpleDynamicClient(scheme, route1, route2)

			filename := fmt.Sprintf("testdata/admission-review/%s.yaml", c.name)
			request, err := newAdmissionReviewFromJSON(filename)
			if err != nil {
				t.Error(err)
			}

			err = processAdmissionReview(request, dynamicClient)
			switch {
			case c.valid && err != nil:
				t.Errorf("got an error: %v", err)
			case !c.valid && err == nil:
				t.Errorf("expect error but didn't get one")
			}
		})
	}
}

func newUnstructuredFromJSON(path string) (*unstructured.Unstructured, error) {
	var route apisix.ApisixRoute

	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	if err := yaml.Unmarshal(content, &route); err != nil {
		return nil, err
	}

	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&route)
	if err != nil {
		return nil, err
	}

	u := unstructured.Unstructured{
		Object: obj,
	}
	return &u, nil
}

func newAdmissionReviewFromJSON(path string) (v1.AdmissionReview, error) {
	var ar v1.AdmissionReview

	content, err := os.ReadFile(path)
	if err != nil {
		return ar, err
	}

	if err := yaml.Unmarshal(content, &ar); err != nil {
		return ar, err
	}

	return ar, nil
}
