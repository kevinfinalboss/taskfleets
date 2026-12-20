package web

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
)

// +kubebuilder:rbac:groups="",resources=secrets,verbs=create

// maxSecretParam is the longest value a secret param takes.
const maxSecretParam = 64 * 1024

// checkSecretValues checks the values of the runbook's secret params the
// same way Resolve checks the others: every problem at once.
func checkSecretValues(rb *tfv1.Runbook, values map[string]string) error {
	declared := map[string]tfv1.Param{}
	for _, p := range rb.Spec.Params {
		if p.Type == tfv1.ParamSecret {
			declared[p.Name] = p
		}
	}
	var problems []string
	for _, p := range rb.Spec.Params {
		if p.Type == tfv1.ParamSecret && p.Required && values[p.Name] == "" {
			problems = append(problems, p.Name+" is required")
		}
	}
	names := make([]string, 0, len(values))
	for k := range values {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, name := range names {
		if _, ok := declared[name]; !ok {
			problems = append(problems, name+" is not a secret param of this runbook")
		} else if len(values[name]) > maxSecretParam {
			problems = append(problems, name+" is too long")
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return nil
}

// nonEmpty drops params left blank, so optional secrets can be skipped.
func nonEmpty(values map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range values {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

// runName picks the name of a new run, so its Secret can be named before
// the run exists.
func runName(runbook string) string {
	const letters = "bcdfghjklmnpqrstvwxz2456789"
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = letters[int(b[i])%len(letters)]
	}
	base := runbook
	if len(base) > 57 {
		base = base[:57]
	}
	return base + "-" + string(b)
}

// secretFor holds a run's secret params, owned by the run so it goes away
// with it.
func secretFor(run *tfv1.Run, values map[string]string) *corev1.Secret {
	data := map[string][]byte{}
	for k, v := range values {
		data[k] = []byte(v)
	}
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      run.Spec.SecretParams.SecretName,
			Namespace: run.Namespace,
			Labels:    map[string]string{"taskfleets.com/run": run.Name, executor.LabelManagedBy: executor.ManagedBy},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: tfv1.GroupVersion.String(), Kind: "Run", Name: run.Name, UID: run.UID,
			}},
		},
		Type:      corev1.SecretTypeOpaque,
		Immutable: new(true),
		Data:      data,
	}
}

// childRunbooks are the runbooks the runbook's steps run, at any depth.
func (s *Server) childRunbooks(ctx context.Context, rb *tfv1.Runbook) ([]*tfv1.Runbook, []string, error) {
	var found []*tfv1.Runbook
	var missing []string
	seen := map[string]bool{rb.Name: true}
	queue := []*tfv1.Runbook{rb}
	for depth := 0; depth < 3 && len(queue) > 0; depth++ {
		var next []*tfv1.Runbook
		for _, parent := range queue {
			for _, st := range parent.Spec.Steps {
				if st.Runbook == "" || seen[st.Runbook] {
					continue
				}
				seen[st.Runbook] = true
				var child tfv1.Runbook
				err := s.Client.Get(ctx, client.ObjectKey{Namespace: rb.Namespace, Name: st.Runbook}, &child)
				if client.IgnoreNotFound(err) != nil {
					return nil, nil, err
				}
				if err != nil {
					missing = append(missing, st.Runbook)
					continue
				}
				found = append(found, &child)
				next = append(next, &child)
			}
		}
		queue = next
	}
	return found, missing, nil
}

// childProblem says why the user cannot run a runbook whose steps run
// other runbooks: one is missing or their role cannot run it. Empty if
// they can.
func (s *Server) childProblem(r *http.Request, rb *tfv1.Runbook) (string, error) {
	children, missing, err := s.childRunbooks(r.Context(), rb)
	if err != nil {
		return "", err
	}
	if len(missing) > 0 {
		return "its steps run " + strings.Join(missing, ", ") + ", which does not exist", nil
	}
	var denied []string
	for _, c := range children {
		if !s.roleFor(r, c).CanRun() {
			denied = append(denied, c.Name)
		}
	}
	if len(denied) > 0 {
		return "its steps run " + strings.Join(denied, ", ") + ", which your role cannot run", nil
	}
	return "", nil
}
