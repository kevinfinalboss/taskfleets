package gitsync

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

// Kinds a repository can hold. Nothing else: a repository must not be able
// to create service accounts, roles or anything else in the cluster.
var Kinds = []string{"Runbook", "Schedule", "Webhook"}

// Problem is a file or object that cannot be applied.
type Problem = tfv1.SyncProblem

// Parsed is what a repository asks for.
type Parsed struct {
	Objects []client.Object
	// Problems with files or objects; the rest can still be applied.
	Problems []Problem
	// BrokenFiles could not be read at all, so objects that came from them
	// must not be pruned.
	BrokenFiles map[string]bool
}

// Source says where the objects go and how to label them.
type Source struct {
	Namespace string
	Name      string // the GitSource
	Dir       string // the directory of the repository it reads
	Commit    string
}

// Parse turns the files into Runbooks, Schedules and Webhooks for the
// source's namespace. Only those kinds are accepted: a repository must not be able
// to create service accounts, roles or anything else in the cluster.
func Parse(src Source, files []File) Parsed {
	out := Parsed{BrokenFiles: map[string]bool{}}
	seen := map[string]string{} // kind/name -> path
	dir := CleanDir(src.Dir)
	for _, f := range files {
		if f.Content == nil {
			out.Problems = append(out.Problems, Problem{Path: f.Path, Message: fmt.Sprintf("larger than %d bytes", MaxFileSize)})
			out.BrokenFiles[f.Path] = true
			continue
		}
		docs, err := splitDocs(f.Content)
		if err != nil {
			out.Problems = append(out.Problems, Problem{Path: f.Path, Message: "not valid YAML: " + err.Error()})
			out.BrokenFiles[f.Path] = true
			continue
		}
		for _, doc := range docs {
			obj, problem := parseDoc(src, dir, f.Path, doc)
			if problem != "" {
				out.Problems = append(out.Problems, Problem{Path: f.Path, Object: objectName(doc), Message: problem})
				out.BrokenFiles[f.Path] = true
				continue
			}
			if obj == nil {
				continue
			}
			key := obj.GetObjectKind().GroupVersionKind().Kind + "/" + obj.GetName()
			if first, dup := seen[key]; dup {
				out.Problems = append(out.Problems, Problem{Path: f.Path, Object: key, Message: "also defined in " + first})
				continue
			}
			seen[key] = f.Path
			out.Objects = append(out.Objects, obj)
		}
	}
	return out
}

func splitDocs(b []byte) ([][]byte, error) {
	r := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(b)))
	var docs [][]byte
	for {
		doc, err := r.Read()
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		if err != nil {
			return nil, err
		}
		if len(bytes.TrimSpace(stripComments(doc))) > 0 {
			docs = append(docs, doc)
		}
	}
}

func stripComments(doc []byte) []byte {
	var out [][]byte
	for line := range bytes.SplitSeq(doc, []byte("\n")) {
		if t := bytes.TrimSpace(line); len(t) > 0 && t[0] != '#' {
			out = append(out, line)
		}
	}
	return bytes.Join(out, []byte("\n"))
}

type typeAndName struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
}

func objectName(doc []byte) string {
	var tn typeAndName
	if yaml.Unmarshal(doc, &tn) != nil || tn.Kind == "" {
		return ""
	}
	return tn.Kind + "/" + tn.Metadata.Name
}

func parseDoc(src Source, dir, file string, doc []byte) (client.Object, string) {
	var tn typeAndName
	if err := yaml.Unmarshal(doc, &tn); err != nil {
		return nil, "not valid YAML: " + err.Error()
	}
	if tn.APIVersion != tfv1.GroupVersion.String() || !slices.Contains(Kinds, tn.Kind) {
		return nil, fmt.Sprintf("only %s Runbook, Schedule and Webhook are applied, not %s %s",
			tfv1.GroupVersion.String(), tn.APIVersion, tn.Kind)
	}
	if tn.Metadata.Name == "" {
		return nil, "metadata.name is missing"
	}
	if tn.Metadata.Namespace != "" && tn.Metadata.Namespace != src.Namespace {
		return nil, fmt.Sprintf("namespace %q is not this project's (%s); leave it out", tn.Metadata.Namespace, src.Namespace)
	}
	var obj client.Object
	switch tn.Kind {
	case "Runbook":
		rb := &tfv1.Runbook{}
		if err := yaml.UnmarshalStrict(doc, rb); err != nil {
			return nil, err.Error()
		}
		if rb.Spec.Folder == "" {
			rb.Spec.Folder = folderOf(dir, file)
		}
		rb.Status = tfv1.RunbookStatus{}
		obj = rb
	case "Schedule":
		sc := &tfv1.Schedule{}
		if err := yaml.UnmarshalStrict(doc, sc); err != nil {
			return nil, err.Error()
		}
		sc.Status = tfv1.ScheduleStatus{}
		obj = sc
	case "Webhook":
		wh := &tfv1.Webhook{}
		if err := yaml.UnmarshalStrict(doc, wh); err != nil {
			return nil, err.Error()
		}
		wh.Status = tfv1.WebhookStatus{}
		obj = wh
	}
	obj.GetObjectKind().SetGroupVersionKind(tfv1.GroupVersion.WithKind(tn.Kind))
	// only what the file says, plus where it came from
	meta := metav1.ObjectMeta{
		Name:        tn.Metadata.Name,
		Namespace:   src.Namespace,
		Labels:      obj.GetLabels(),
		Annotations: obj.GetAnnotations(),
	}
	if meta.Labels == nil {
		meta.Labels = map[string]string{}
	}
	if meta.Annotations == nil {
		meta.Annotations = map[string]string{}
	}
	meta.Labels[tfv1.LabelGitSource] = src.Name
	meta.Annotations[tfv1.AnnotationGitPath] = file
	meta.Annotations[tfv1.AnnotationGitCommit] = src.Commit
	switch o := obj.(type) {
	case *tfv1.Runbook:
		o.ObjectMeta = meta
	case *tfv1.Schedule:
		o.ObjectMeta = meta
	case *tfv1.Webhook:
		o.ObjectMeta = meta
	}
	return obj, ""
}

// folderOf is the catalog folder of a file: its directory, relative to the
// directory the source reads.
func folderOf(dir, file string) string {
	d := path.Dir(file)
	if d == "." {
		d = ""
	}
	if dir != "" {
		if d == dir {
			return ""
		}
		d = strings.TrimPrefix(d, dir+"/")
	}
	return d
}
