package web

import (
	"net/http"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

// Annotations on a namespace that name and describe it as a project.
const (
	AnnotationProjectName        = "taskfleets.com/project-name"
	AnnotationProjectDescription = "taskfleets.com/project-description"
)

// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch

// Project is a namespace with runbooks in it.
type Project struct {
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Runbooks    int    `json:"runbooks"`
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	var list tfv1.RunbookList
	if err := s.Client.List(r.Context(), &list); err != nil {
		writeInternal(w, r, err)
		return
	}
	counts := map[string]int{}
	for i := range list.Items {
		if s.roleFor(r, &list.Items[i]).CanSee() {
			counts[list.Items[i].Namespace]++
		}
	}
	out := make([]Project, 0, len(counts))
	for ns, n := range counts {
		p := Project{Namespace: ns, Name: ns, Runbooks: n}
		var obj corev1.Namespace
		err := s.Client.Get(r.Context(), client.ObjectKey{Name: ns}, &obj)
		switch {
		case err == nil:
			if name := strings.TrimSpace(obj.Annotations[AnnotationProjectName]); name != "" {
				p.Name = name
			}
			p.Description = strings.TrimSpace(obj.Annotations[AnnotationProjectDescription])
		case !apierrors.IsNotFound(err):
			writeInternal(w, r, err)
			return
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Project) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.Namespace, b.Namespace)
	})
	writeJSON(w, http.StatusOK, out)
}
