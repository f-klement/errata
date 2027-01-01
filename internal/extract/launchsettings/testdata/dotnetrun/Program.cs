using System.Collections;
using System.Text.Json;
var d = Environment.GetEnvironmentVariables();
var keys = new SortedDictionary<string, string?>(StringComparer.Ordinal);
foreach (DictionaryEntry e in d) keys[(string)e.Key] = (string?)e.Value;
Console.WriteLine("PROBE:" + JsonSerializer.Serialize(new Dictionary<string, object?> { ["env"] = "", ["keys"] = keys }));
