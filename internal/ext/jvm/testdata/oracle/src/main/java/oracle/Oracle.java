package oracle;

import com.fasterxml.jackson.core.type.TypeReference;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.io.File;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.TreeMap;

/**
 * Reads each case of a corpus's inputs, a tree of files and the keys to ask for, as Spring Boot,
 * Logback or Log4j 2 reads it, and prints what each made of it as JSON: one object a case, in
 * order. The first argument names the tool, the second the inputs file oracle_test.go writes.
 *
 * <p>A case's files are written into a fresh directory, which a class loader of its own puts on
 * the class path, so each tool looks for its configuration there as it looks on an application's
 * class path.
 */
public final class Oracle {
  private Oracle() {}

  public static void main(String[] args) throws Exception {
    ObjectMapper om = new ObjectMapper();
    List<Map<String, Object>> cases = om.readValue(new File(args[1]), new TypeReference<>() {});
    List<Map<String, Object>> out = new ArrayList<>();
    for (Map<String, Object> c : cases) {
      Path dir = write(c);
      Map<String, Object> result =
          switch (args[0]) {
            case "spring" ->
                SpringOracle.run(c, new URLClassLoader(new URL[] {dir.toUri().toURL()}, Oracle.class.getClassLoader()));
            case "logback" -> isolated("oracle.LogbackOracle", c, dir);
            case "log4j2" -> isolated("oracle.Log4jOracle", c, dir);
            default -> throw new IllegalArgumentException(args[0]);
          };
      result.put("input", c);
      out.add(result);
    }
    om.writerWithDefaultPrettyPrinter().writeValue(System.out, out);
  }

  /**
   * Runs the oracle class in a class loader of its own whose path is the case's directory, then
   * the oracle's own class path: Logback and Log4j look for their configuration through the loader
   * that loaded them, and keep their state in static fields, so each case loads them afresh.
   */
  @SuppressWarnings("unchecked")
  static Map<String, Object> isolated(String oracle, Map<String, Object> c, Path dir) throws Exception {
    List<URL> urls = new ArrayList<>();
    urls.add(dir.toUri().toURL());
    for (String p : System.getProperty("java.class.path").split(File.pathSeparator)) {
      urls.add(Path.of(p).toUri().toURL());
    }
    try (URLClassLoader cl = new URLClassLoader(urls.toArray(new URL[0]), ClassLoader.getPlatformClassLoader())) {
      Thread.currentThread().setContextClassLoader(cl);
      Class<?> k = Class.forName(oracle, true, cl);
      return (Map<String, Object>) k.getMethod("run", Map.class, ClassLoader.class).invoke(null, c, cl);
    } finally {
      Thread.currentThread().setContextClassLoader(Oracle.class.getClassLoader());
    }
  }

  @SuppressWarnings("unchecked")
  static Path write(Map<String, Object> c) throws Exception {
    Path dir = Files.createTempDirectory("case");
    Map<String, String> files = (Map<String, String>) c.get("files");
    for (Map.Entry<String, String> e : new TreeMap<>(files).entrySet()) {
      Path p = dir.resolve(e.getKey());
      Files.createDirectories(p.getParent());
      Files.write(p, e.getValue().getBytes(StandardCharsets.UTF_8));
    }
    return dir;
  }

  @SuppressWarnings("unchecked")
  static List<String> strings(Map<String, Object> c, String key) {
    Object v = c.get(key);
    return v == null ? List.of() : (List<String>) v;
  }

  static String describe(Throwable t) {
    String m = t.getMessage();
    return t.getClass().getName() + (m == null ? "" : ": " + m.lines().findFirst().orElse(""));
  }

  static Map<String, Object> result() {
    return new LinkedHashMap<>();
  }
}
