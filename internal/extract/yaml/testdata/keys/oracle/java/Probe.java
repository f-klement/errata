// The SnakeYAML oracle: in eclipse-temurin:21-jdk, with the snakeyaml jar of
// the release Maven Central names, java -cp snakeyaml.jar Probe.java in a
// directory holding keys.txt writes snakeyaml.jsonl: each text, the class
// of the key new Yaml().load makes of a plain key of it, and String.valueOf.
import java.nio.file.*;
import java.util.*;
import org.yaml.snakeyaml.Yaml;

public class Probe {
    static String q(String s) {
        return "\"" + s.replace("\\", "\\\\").replace("\"", "\\\"") + "\"";
    }
    public static void main(String[] a) throws Exception {
        System.out.println("[\"#snakeyaml\", " + q(String.valueOf(Yaml.class.getPackage().getImplementationVersion())) + "]");
        for (String t : Files.readAllLines(Path.of("keys.txt"))) {
            if (t.isEmpty()) continue;
            String type, key;
            try {
                Map<Object, Object> m = new Yaml().load(t + ": 0\n");
                Object k = m.keySet().iterator().next();
                type = k == null ? "null" : k.getClass().getSimpleName();
                key = String.valueOf(k);
            } catch (Exception e) { type = "ERROR"; key = e.getClass().getSimpleName(); }
            System.out.println("[" + q(t) + ", " + q(type) + ", " + q(key) + "]");
        }
    }
}
