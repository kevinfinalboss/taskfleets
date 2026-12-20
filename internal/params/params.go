// Package params checks the values a run gives against the parameters its
// runbook declares, and turns them into environment variables.
package params

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

// EnvPrefix starts the name of every parameter variable.
const EnvPrefix = "TF_PARAM_"

// Resolve validates values against the declared params and fills in
// defaults. It reports every problem at once, so a person can fix the form in
// one go.
func Resolve(declared []tfv1.Param, values map[string]string) (map[string]string, error) {
	resolved := make(map[string]string, len(declared))
	var problems []string

	known := make(map[string]bool, len(declared))
	for _, p := range declared {
		known[p.Name] = true
		value, set := values[p.Name]
		if p.Type == tfv1.ParamSecret {
			// secret values never travel in the Run: see SecretParams
			if set {
				problems = append(problems, fmt.Sprintf("%s is a secret param; its value cannot be given in plain text", p.Name))
			}
			continue
		}
		if !set || value == "" {
			value = p.Default
		}
		if value == "" {
			if p.Required {
				problems = append(problems, fmt.Sprintf("%s is required", p.Name))
			}
			continue
		}
		if err := check(p, value); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", p.Name, err))
			continue
		}
		resolved[p.Name] = value
	}

	for _, name := range sortedKeys(values) {
		if !known[name] {
			problems = append(problems, fmt.Sprintf("%s is not a parameter of this runbook", name))
		}
	}

	if len(problems) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return resolved, nil
}

func check(p tfv1.Param, value string) error {
	switch p.Type {
	case tfv1.ParamNumber:
		if _, err := strconv.ParseFloat(value, 64); err != nil {
			return fmt.Errorf("%q is not a number", value)
		}
	case tfv1.ParamBoolean:
		if value != "true" && value != "false" {
			return fmt.Errorf("%q must be true or false", value)
		}
	case tfv1.ParamChoice:
		if p.ChoicesFrom != nil {
			// the choices come from the cluster when the form opens; the
			// web checks the value against them
			return nil
		}
		if !slices.Contains(p.Choices, value) {
			return fmt.Errorf("%q is not one of %s", value, strings.Join(p.Choices, ", "))
		}
	default:
		if p.Pattern != "" {
			re, err := regexp.Compile(p.Pattern)
			if err != nil {
				return fmt.Errorf("the runbook's pattern %q is invalid", p.Pattern)
			}
			if !re.MatchString(value) {
				return fmt.Errorf("%q does not match %s", value, p.Pattern)
			}
		}
	}
	return nil
}

// EnvName is the variable a parameter reaches the container as.
func EnvName(param string) string {
	return EnvPrefix + strings.ToUpper(strings.ReplaceAll(param, "-", "_"))
}

// Env turns resolved values into environment variables, in a stable order.
func Env(resolved map[string]string) []corev1.EnvVar {
	env := make([]corev1.EnvVar, 0, len(resolved))
	for _, name := range sortedKeys(resolved) {
		env = append(env, corev1.EnvVar{Name: EnvName(name), Value: resolved[name]})
	}
	return env
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
