// Prints the configuration ASP.NET Core builds, as oracle.sh asks for it:
// with --cases <dir>, for each case of mode env, WebApplication.CreateBuilder
// over the case's root at the case's environment; with no --cases, once, for
// the run dotnet run --launch-profile starts in the current directory. Each
// answer is one line starting ORACLE: and then JSON: every key
// AsEnumerable lists with its value (null for a section), and each
// connection string's pairs as DbConnectionStringBuilder reads them; or the
// exception CreateBuilder threw.
using System.Data.Common;
using System.Text.Json;

if (args.Length == 2 && args[0] == "--cases")
{
    foreach (var c in Directory.GetDirectories(args[1]).OrderBy(d => d, StringComparer.Ordinal))
    {
        using var meta = JsonDocument.Parse(File.ReadAllText(Path.Combine(c, "case.json")));
        if (meta.RootElement.GetProperty("mode").GetString() != "env")
        {
            continue;
        }
        var env = meta.RootElement.GetProperty("environment").GetString();
        var root = Path.Combine(c, "root");
        Console.WriteLine("ORACLE:" + Path.GetFileName(c) + " " + Answer(() => WebApplication.CreateBuilder(new WebApplicationOptions { ContentRootPath = root, EnvironmentName = env, Args = [] }).Configuration));
    }
    return;
}
Console.WriteLine("ORACLE:- " + Answer(() => WebApplication.CreateBuilder(args).Configuration));

static string Answer(Func<IConfiguration> build)
{
    IConfiguration cfg;
    try
    {
        cfg = build();
    }
    catch (Exception e)
    {
        return JsonSerializer.Serialize(new Dictionary<string, string?> { ["error"] = e.GetType().Name + ": " + e.Message, ["inner"] = e.InnerException?.Message });
    }
    var keys = cfg.AsEnumerable().Select(kv => new[] { kv.Key, kv.Value }).ToList();
    var conns = new Dictionary<string, object?>();
    foreach (var cs in cfg.GetSection("ConnectionStrings").GetChildren())
    {
        if (cs.Value is null)
        {
            continue;
        }
        try
        {
            var b = new DbConnectionStringBuilder { ConnectionString = cs.Value };
            conns[cs.Key] = b.Keys.Cast<string>().Select(k => new[] { k, b[k]?.ToString() }).ToList();
        }
        catch (Exception e)
        {
            conns[cs.Key] = e.GetType().Name + ": " + e.Message;
        }
    }
    return JsonSerializer.Serialize(new Dictionary<string, object?> { ["keys"] = keys, ["conns"] = conns });
}
