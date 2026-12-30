package oracle;

import ch.qos.logback.classic.Level;
import ch.qos.logback.classic.Logger;
import ch.qos.logback.classic.LoggerContext;
import ch.qos.logback.classic.spi.ILoggingEvent;
import ch.qos.logback.classic.util.ContextInitializer;
import ch.qos.logback.core.Appender;
import ch.qos.logback.core.FileAppender;
import ch.qos.logback.core.status.Status;
import java.util.ArrayList;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * Logback's reading of a case: a fresh LoggerContext configured as Logback configures itself from
 * the class path, then each named logger's own level, every appender attached to a logger with
 * the file of a FileAppender, and the status messages at ERROR.
 */
public final class LogbackOracle {
  private LogbackOracle() {}

  public static Map<String, Object> run(Map<String, Object> c, ClassLoader cl) {
    Map<String, Object> out = Oracle.result();
    LoggerContext ctx = new LoggerContext();
    ctx.setName("oracle");
    out.put("pristine", String.valueOf(ctx.getLogger(Logger.ROOT_LOGGER_NAME).getLevel()));
    try {
      new ContextInitializer(ctx).autoConfig(cl);
    } catch (Throwable t) {
      out.put("error", Oracle.describe(t));
      return out;
    }
    List<String> errors = new ArrayList<>();
    for (Status s : ctx.getStatusManager().getCopyOfStatusList()) {
      if (s.getEffectiveLevel() >= Status.ERROR) {
        errors.add(s.getMessage());
      }
    }
    out.put("errors", errors);
    Map<String, Object> levels = new LinkedHashMap<>();
    Map<String, Object> attached = new LinkedHashMap<>();
    for (String name : Oracle.strings(c, "loggers")) {
      Logger l = name.equals("ROOT") ? ctx.getLogger(Logger.ROOT_LOGGER_NAME) : ctx.exists(name);
      Level level = l == null ? null : l.getLevel();
      levels.put(name, level == null ? null : level.toString());
      List<String> names = new ArrayList<>();
      if (l != null) {
        for (Iterator<Appender<ILoggingEvent>> it = l.iteratorForAppenders(); it.hasNext(); ) {
          names.add(it.next().getName());
        }
      }
      attached.put(name, names);
    }
    out.put("levels", levels);
    out.put("attached", attached);
    Map<String, Object> appenders = new LinkedHashMap<>();
    for (Logger l : ctx.getLoggerList()) {
      for (Iterator<Appender<ILoggingEvent>> it = l.iteratorForAppenders(); it.hasNext(); ) {
        Appender<ILoggingEvent> a = it.next();
        Map<String, Object> one = new LinkedHashMap<>();
        one.put("class", a.getClass().getName());
        if (a instanceof FileAppender<?> f) {
          one.put("file", f.getFile());
        }
        appenders.put(a.getName(), one);
      }
    }
    out.put("appenders", appenders);
    ctx.stop();
    return out;
  }
}
