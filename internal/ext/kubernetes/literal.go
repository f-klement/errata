package kubernetes

// varying are the template functions of Helm v4.3.2 whose value errata
// cannot vouch for, each with what it reads: a random source, Go's map
// order (sprig's keys and values), the clock, the machine's time zone or
// operating system, or DNS, which Helm's getHostByName answers with ""
// while the engine's EnableDNS is false. A value one of them makes differs
// from run to run or from machine to machine, or is not what a cluster
// would get, so every object of a template that reaches one is not literal
// (reach). lookup, which would read a cluster, fails the render instead
// (offline). TestEveryTemplateFunctionIsSorted holds the table to Helm's
// and sprig's function maps.
var varying = map[string]string{
	"randAlpha":                "a random source",
	"randAlphaNum":             "a random source",
	"randAscii":                "a random source",
	"randNumeric":              "a random source",
	"randInt":                  "a random source",
	"randBytes":                "a random source",
	"shuffle":                  "a random source",
	"uuidv4":                   "a random source",
	"bcrypt":                   "a random source",
	"htpasswd":                 "a random source",
	"encryptAES":               "a random source",
	"genPrivateKey":            "a random source",
	"genCA":                    "a random source and the clock",
	"genCAWithKey":             "the clock",
	"genSelfSignedCert":        "a random source and the clock",
	"genSelfSignedCertWithKey": "the clock",
	"genSignedCert":            "a random source and the clock",
	"genSignedCertWithKey":     "the clock",
	"now":                      "the clock",
	"ago":                      "the clock",
	"durationRound":            "the clock, for a time",
	"date":                     "the clock, for a value that is no time, and the machine's time zone",
	"date_in_zone":             "the clock, for a value that is no time, and the machine's time zone for Local",
	"dateInZone":               "the clock, for a value that is no time, and the machine's time zone for Local",
	"htmlDate":                 "the clock, for a value that is no time, and the machine's time zone",
	"htmlDateInZone":           "the clock, for a value that is no time, and the machine's time zone for Local",
	"toDate":                   "the machine's time zone",
	"mustToDate":               "the machine's time zone",
	"osBase":                   "the machine's operating system",
	"osClean":                  "the machine's operating system",
	"osDir":                    "the machine's operating system",
	"osExt":                    "the machine's operating system",
	"osIsAbs":                  "the machine's operating system",
	"getHostByName":            "DNS, which a render does not ask",
	"keys":                     "Go's map order, which differs from run to run",
	"values":                   "Go's map order, which differs from run to run",
}
