package providerhost

import "github.com/jeffpierce/gormlin/internal/credentialclass"

func requiredSubjectNamespace(class string) string {
	qualification, ok := credentialclass.Lookup(class)
	if !ok {
		return ""
	}
	return qualification.RequiredSubjectNamespace
}
