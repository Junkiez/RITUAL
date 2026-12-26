package ritual;

import com.intellij.lang.Language;

public final class RitualLanguage extends Language {
  public static final RitualLanguage INSTANCE = new RitualLanguage();

  private RitualLanguage() {
    super("Ritual");
  }
}
