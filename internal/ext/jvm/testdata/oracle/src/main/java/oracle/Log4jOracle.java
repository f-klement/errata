package oracle;

import java.lang.reflect.Method;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import org.apache.logging.log4j.Level;
import org.apache.logging.log4j.core.Appender;
import org.apache.logging.log4j.core.LoggerContext;
import org.apache.logging.log4j.core.config.Configuration;
import org.apache.logging.log4j.core.config.ConfigurationFactory;
import org.apache.logging.log4j.core.config.LoggerConfig;
import org.apache.logging.log4j.status.StatusData;
import org.apache.logging.log4j.status.StatusListener;
import org.apache.logging.log4j.status.StatusLogger;

/**
 * Log4j 2's reading of a case: the configuration ConfigurationFactory finds on the class path,
 * started in a fresh LoggerContext, then each named logger's own level, every appender with its
 * class and file, and the status messages at ERROR.
 */
public final class Log4jOracle {
  private Log4jOracle() {}

  static final List<String> ERRORS = new ArrayList<>();

  static {
    StatusLogger.getLogger()
        .registerListener(
            new StatusListener() {
              @Override
              public void log(StatusData data) {
                ERRORS.add(data.getFormattedStatus().lines().findFirst().orElse(""));
              }

              @Override
              public Level getStatusLevel() {
                return Level.ERROR;
              }

              @Override
              public void close() {}
            });
  }

  public static Map<String, Object> run(Map<String, Object> c, ClassLoader cl) {
    Map<String, Object> out = Oracle.result();
    ERRORS.clear();
    LoggerContext ctx = new LoggerContext("oracle");
    Configuration conf;
    try {
      conf = ConfigurationFactory.getInstance().getConfiguration(ctx, "oracle", null, cl);
      ctx.start(conf);
      conf = ctx.getConfiguration();
    } catch (Throwable t) {
      out.put("error", Oracle.describe(t));
      return out;
    }
    out.put("configuration", conf.getClass().getSimpleName());
    out.put("errors", new ArrayList<>(ERRORS));
    Map<String, Object> levels = new LinkedHashMap<>();
    Map<String, Object> attached = new LinkedHashMap<>();
    for (String name : Oracle.strings(c, "loggers")) {
      LoggerConfig l = name.equals("ROOT") ? conf.getRootLogger() : conf.getLoggers().get(name);
      Level level = l == null ? null : l.getExplicitLevel();
      levels.put(name, level == null ? null : level.toString());
      attached.put(name, l == null ? List.of() : new ArrayList<>(l.getAppenders().keySet()));
    }
    out.put("levels", levels);
    out.put("attached", attached);
    Map<String, Object> appenders = new LinkedHashMap<>();
    for (Map.Entry<String, Appender> e : conf.getAppenders().entrySet()) {
      Map<String, Object> one = new LinkedHashMap<>();
      one.put("class", e.getValue().getClass().getName());
      try {
        Method m = e.getValue().getClass().getMethod("getFileName");
        one.put("file", m.invoke(e.getValue()));
      } catch (NoSuchMethodException ignored) {
        // not a file appender
      } catch (Exception x) {
        one.put("file", Map.of("error", Oracle.describe(x)));
      }
      appenders.put(e.getKey(), one);
    }
    out.put("appenders", appenders);
    ctx.stop();
    return out;
  }
}
