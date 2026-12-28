package clusterconfig

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// minikube start reads its config file, config.json under MINIKUBE_HOME,
// with viper, which loads the JSON object and reads each key in any case,
// and takes a setting from it where its own flag is not given. minikube
// config set writes only the settings minikube v1.39.0 lists
// (cmd/minikube/cmd/config/config.go), so the plugin takes those as keys.
// A number is the text Go prints for its float64.

// minikubeSettings are the settings of minikube v1.39.0's config file.
var minikubeSettings = []string{
	"driver", "vm-driver", "container-runtime", "feature-gates", "v", "cpus", "disk-size", "host-only-cidr",
	"memory", "log_dir", "kubernetes-version", "iso-url", "WantUpdateNotification", "WantBetaUpdateNotification",
	"ReminderWaitPeriodInHours", "WantNoneDriverWarning", "WantVirtualBoxDriverWarning", "profile", "bootstrapper",
	"insecure-registry", "hyperv-virtual-switch", "disable-driver-mounts", "cache", "EmbedCerts", "native-ssh",
	"rootless", "MaxAuditEntries", "dns-servers", "mdns",
}

// checkMinikubeKey refuses a key that is no setting of minikube's config.
func checkMinikubeKey(key string) error {
	if slices.Contains(minikubeSettings, key) {
		return nil
	}
	return fmt.Errorf("key is %s, which is no setting of minikube v1.39.0's config; minikube config set takes %s", strconv.Quote(key), quoted(minikubeSettings))
}

// minikubeValues is the setting the spec reads in t, minikube's config
// file: its key, or kubernetes-version for the Kubernetes version. A key
// written twice in two cases is an error: viper reads it once, and which
// is its to say.
func minikubeValues(s spec, t *tree) ([]check.Value, string, error) {
	top := t.docs[0]
	if top.Shape != core.Mapping {
		return nil, "", t.shapeError(top, "the file", "minikube reads a JSON object and refuses the file")
	}
	key := cmpOr(s.key, "kubernetes-version")
	var found *core.Node
	for i, k := range top.Keys {
		if !strings.EqualFold(k, key) {
			continue
		}
		if found != nil {
			return nil, "", fmt.Errorf("%s:%d: %s is written twice, in two cases; viper reads keys in any case and keeps one, so the plugin refuses", t.file, top.Vals[i].Line, core.Quote(key))
		}
		found = top.Vals[i]
	}
	if !present(found) {
		return nil, "", nil
	}
	if found.Shape != core.Scalar {
		return nil, "", t.shapeError(found, key, "minikube reads a string, a number or a bool")
	}
	v := t.value(found, found.Text, false)
	if s.fact == factVersion {
		v.NotLiteral = v.NotLiteral || !versionTag.MatchString(found.Text)
	}
	return []check.Value{v}, "", nil
}
