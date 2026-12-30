package jvm

import (
	"github.com/f-klement/errata/internal/plugin/wire"
)

// tool is one tool the kind reads: its name, what an entry of it takes,
// the files it looks for on the class path, and its read.
type tool struct {
	name string
	// selects are the reads an entry of the tool chooses among with
	// select; none for a tool whose key alone says what to read.
	selects []string
	// profiles says the tool's entries may name the active profiles.
	profiles bool
	// names are the files the tool looks for in the class path directory,
	// in its order; patterns are the files it makes from a profile's name.
	names, patterns []string
	// checkKey refuses a key the tool cannot have, nil for none.
	checkKey func(key string) error
	// read is the values of an entry of spec s among files, why there is
	// none, or why the plugin cannot say.
	read func(s spec, files []wire.File) ([]wire.Value, string, error)
}

// Selects of the logging tools.
const (
	selLevel     = "level"
	selAppenders = "appenders"
	selFile      = "file"
)

// loggingSelects are what a logging tool's entry reads.
var loggingSelects = []string{selLevel, selAppenders, selFile}

// tools are the tools the kind reads, by name.
var tools = []*tool{
	{
		name: "spring", profiles: true,
		// Spring Boot looks in classpath:/ and then classpath:/config/, the
		// later overriding the earlier, for application with each extension
		// its property source loaders take: properties and xml
		// (PropertiesPropertySourceLoader), yml and yaml
		// (YamlPropertySourceLoader); StandardConfigDataLocationResolver,
		// and "Externalizing Configuration" in the reference. A profile p
		// adds application-p with the same extensions in both places.
		names: []string{
			"application.properties", "application.xml", "application.yml", "application.yaml",
			"config/application.properties", "config/application.xml", "config/application.yml", "config/application.yaml",
		},
		patterns: []string{
			"application-*.properties", "application-*.xml", "application-*.yml", "application-*.yaml",
			"config/application-*.properties", "config/application-*.xml", "config/application-*.yml", "config/application-*.yaml",
		},
		checkKey: checkSpringKey,
		read:     readSpring,
	},
	{
		name: "logback", selects: loggingSelects,
		// Logback's DefaultJoranConfigurator takes the first of
		// logback-test.xml and logback.xml on the class path (Logback 1.5,
		// "Configuration" in the manual; logback.groovy went in 1.3).
		names: logbackNames,
		read:  readLogback,
	},
	{
		name: "log4j2", selects: loggingSelects,
		// ConfigurationFactory.Factory tries the test files, then the
		// others, each through the factories by their order: properties,
		// YAML (.yml, then .yaml), JSON (.json, then .jsn), XML ("Automatic
		// Configuration" in the Log4j 2 manual; the probes of oracle_test.go
		// showed the order).
		names: log4j2Names,
		read:  readLog4j2,
	},
}

// toolNamed is the tool called name, nil when there is none.
func toolNamed(name string) *tool {
	for _, t := range tools {
		if t.name == name {
			return t
		}
	}
	return nil
}

// toolNames are the tools' names, in order.
func toolNames() []string {
	out := make([]string, len(tools))
	for i, t := range tools {
		out[i] = t.name
	}
	return out
}
