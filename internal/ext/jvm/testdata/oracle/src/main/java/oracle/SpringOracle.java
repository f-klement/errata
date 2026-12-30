package oracle;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import org.springframework.boot.Banner;
import org.springframework.boot.SpringApplication;
import org.springframework.boot.WebApplicationType;
import org.springframework.boot.context.properties.bind.Bindable;
import org.springframework.boot.context.properties.bind.Binder;
import org.springframework.context.ConfigurableApplicationContext;
import org.springframework.context.annotation.Configuration;
import org.springframework.core.env.Environment;
import org.springframework.core.io.DefaultResourceLoader;

/**
 * Spring Boot's reading of a case: the application started with the case's arguments, such as
 * --spring.profiles.active=a,b, and its class loader's directory as the class path, then for each
 * key what Environment.getProperty returns and what the Binder binds as a list of strings.
 */
final class SpringOracle {
  private SpringOracle() {}

  @Configuration(proxyBeanMethods = false)
  static class Empty {}

  static Map<String, Object> run(Map<String, Object> c, ClassLoader cl) {
    Map<String, Object> out = Oracle.result();
    SpringApplication app = new SpringApplication(new DefaultResourceLoader(cl), Empty.class);
    app.setWebApplicationType(WebApplicationType.NONE);
    app.setBannerMode(Banner.Mode.OFF);
    app.setLogStartupInfo(false);
    app.setRegisterShutdownHook(false);
    String[] args = Oracle.strings(c, "args").toArray(new String[0]);
    try (ConfigurableApplicationContext ctx = app.run(args)) {
      Environment env = ctx.getEnvironment();
      out.put("active", Arrays.asList(env.getActiveProfiles()));
      Map<String, Object> props = new LinkedHashMap<>();
      Map<String, Object> lists = new LinkedHashMap<>();
      for (String key : Oracle.strings(c, "keys")) {
        try {
          props.put(key, env.getProperty(key));
        } catch (Throwable t) {
          props.put(key, Map.of("error", Oracle.describe(t)));
        }
        try {
          List<String> l = Binder.get(env).bind(key, Bindable.listOf(String.class)).orElse(null);
          lists.put(key, l == null ? null : new ArrayList<>(l));
        } catch (Throwable t) {
          lists.put(key, Map.of("error", Oracle.describe(t)));
        }
      }
      out.put("props", props);
      out.put("lists", lists);
    } catch (Throwable t) {
      out.put("error", Oracle.describe(t));
    }
    return out;
  }
}
