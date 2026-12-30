package devloop

import (
	"regexp"
	"strings"
)

// Tilt 0.38.0 reads the ref of a docker_build or a custom_build, and each
// extra_tag and image_deps, with reference.ParseNormalizedNamed of
// github.com/distribution/reference v0.6.0, which validates a digest with
// github.com/opencontainers/go-digest v1.0.0. The rules below are copied
// from those two packages, so the plugin decides what Tilt refuses
// without linking them; a test holds them to the packages themselves.

// The grammar of distribution/reference's regexp.go.
const (
	refAlphanumeric  = `[a-z0-9]+`
	refSeparator     = `(?:[._]|__|[-]+)`
	refDomainPart    = `(?:[a-zA-Z0-9]|[a-zA-Z0-9][a-zA-Z0-9-]*[a-zA-Z0-9])`
	refOptionalPort  = `(?::[0-9]+)?`
	refTag           = `[\w][\w.-]{0,127}`
	refDigest        = `[A-Za-z][A-Za-z0-9]*(?:[-_+.][A-Za-z][A-Za-z0-9]*)*[:][[:xdigit:]]{32,}`
	refIPv6          = `\[(?:[a-fA-F0-9:]+)\]`
	refDomainName    = refDomainPart + `(?:\.` + refDomainPart + `)*`
	refHost          = `(?:` + refDomainName + `|` + refIPv6 + `)`
	refDomainAndPort = refHost + refOptionalPort
	refPathComponent = refAlphanumeric + `(?:` + refSeparator + refAlphanumeric + `)*`
	refRemoteName    = refPathComponent + `(?:/` + refPathComponent + `)*`
	refName          = `(?:` + refDomainAndPort + `/)?` + refRemoteName
)

var (
	refPattern        = regexp.MustCompile(`^(` + refName + `)(?::(` + refTag + `))?(?:@(` + refDigest + `))?$`)
	refNamePattern    = regexp.MustCompile(`^(?:(` + refDomainAndPort + `)/)?(` + refRemoteName + `)$`)
	refIdentifier     = regexp.MustCompile(`^[a-f0-9]{64}$`)
	refDigestEncoding = map[string]*regexp.Regexp{
		"sha256": regexp.MustCompile(`^[a-f0-9]{64}$`),
		"sha384": regexp.MustCompile(`^[a-f0-9]{96}$`),
		"sha512": regexp.MustCompile(`^[a-f0-9]{128}$`),
	}
)

// refPathMax is the longest repository path the grammar takes.
const refPathMax = 255

// normalizedRef is s as ParseNormalizedNamed reads it, with Docker Hub's
// docker.io and library/ filled in, and "" with why Tilt refuses s when
// it does: a 64 hex digit name, an upper case letter in the repository,
// anything the grammar has no place for, a path past 255 bytes, or a
// digest of an algorithm go-digest does not know or of the wrong form.
// Two refs Tilt takes for one image have one normalizedRef.
func normalizedRef(s string) (string, string) {
	if refIdentifier.MatchString(s) {
		return "", "a name of 64 hex digits is an image ID, not a repository"
	}
	// ParseNormalizedNamed refuses a repository name, up to the first
	// colon, of an upper case letter next. The grammar refuses each such
	// name as well: a path component is lower case, and an upper case
	// digest algorithm is none go-digest knows. So the copy leaves that
	// check out, and TestPropertyRefsAsDistributionReadsThem holds it to
	// the original.
	domain, remainder := splitDockerDomain(s)
	full := domain + "/" + remainder
	m := refPattern.FindStringSubmatch(full)
	if m == nil {
		return "", "it is no image reference"
	}
	if len(refPath(m[1])) > refPathMax {
		return "", "the repository name is longer than 255 bytes"
	}
	if m[3] != "" && !validDigest(m[3]) {
		return "", "its digest is not one go-digest reads"
	}
	return full, ""
}

// refPath is the repository path of name, as Parse splits it from the
// registry.
func refPath(name string) string {
	if m := refNamePattern.FindStringSubmatch(name); len(m) == 3 {
		return m[2]
	}
	return name
}

// validDigest reports whether go-digest's Parse reads d: an algorithm it
// knows, with the encoding that algorithm's digest has.
func validDigest(d string) bool {
	alg, encoded, _ := strings.Cut(d, ":")
	re, ok := refDigestEncoding[alg]
	return ok && re.MatchString(encoded)
}

// splitDockerDomain is distribution/reference's: the registry of name and
// the rest, docker.io for a name whose first part is no host, and the
// library/ namespace for a name of one part there.
func splitDockerDomain(name string) (string, string) {
	domain, remote, ok := strings.Cut(name, "/")
	switch {
	case !ok:
		domain, remote = "docker.io", name
	case domain == "index.docker.io":
		domain = "docker.io"
	case domain == "localhost", strings.ContainsAny(domain, ".:"), strings.ToLower(domain) != domain:
	default:
		domain, remote = "docker.io", name
	}
	if domain == "docker.io" && !strings.ContainsRune(remote, '/') {
		remote = "library/" + remote
	}
	return domain, remote
}
