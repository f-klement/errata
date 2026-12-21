package truenas

import (
	"slices"
	"strings"
)

// Methods are the middleware's methods a read may call, the read list:
// each one returns state and changes none. An object that names a method
// off it is refused when the config loads, naming the list. The list is
// this plugin's, not the protocol's: a method joins it in a release of
// the plugin, after a person has read in the middleware's published API
// that it changes nothing, and the lock's pin of that release is what
// lets a repository call it. Each method but system.version is documented
// for TrueNAS 27.1 (api.truenas.com/v27.1) with a required role that ends
// in _READ, which the Read-Only Administrator privilege holds:
//
//   - container.device.query: the devices of the host's containers, their
//     bind mounts (FILESYSTEM), NICs, GPUs and USB devices
//     (CONTAINER_DEVICE_READ).
//   - container.query: the host's containers, with autostart, status,
//     idmap and their devices (CONTAINER_READ).
//   - cronjob.query: the cron jobs, with command, user and schedule
//     (SYSTEM_CRON_READ).
//   - initshutdownscript.query: the init and shutdown scripts and commands,
//     with when (PREINIT, POSTINIT or SHUTDOWN) and enabled
//     (SYSTEM_CRON_READ).
//   - sharing.nfs.query: the NFS shares, with path, hosts and networks
//     (SHARING_NFS_READ).
//   - system.advanced.config: the advanced settings, the syslog targets
//     (syslogservers) among them (SYSTEM_ADVANCED_READ).
//   - system.version: the release the host runs, as a JSON string.
//   - tunable.query: the tunables, with type, var, value and enabled
//     (SYSTEM_TUNABLE_READ).
var Methods = []string{
	"container.device.query",
	"container.query",
	"cronjob.query",
	"initshutdownscript.query",
	"sharing.nfs.query",
	"system.advanced.config",
	"system.version",
	"tunable.query",
}

// isMethod reports whether m is on the read list.
func isMethod(m string) bool { return slices.Contains(Methods, m) }

// isQuery reports whether m, a method of the read list, is a query, whose
// two params are query filters and query options; the list's other
// methods take no params.
func isQuery(m string) bool { return strings.HasSuffix(m, ".query") }
