package ritual;

import com.intellij.openapi.fileTypes.LanguageFileType;
import com.intellij.openapi.util.IconLoader;
import javax.swing.Icon;

public final class RitualFileType extends LanguageFileType {
  public static final Icon ICON = IconLoader.getIcon("/icons/ritual.svg", RitualFileType.class);
  public static final RitualFileType INSTANCE = new RitualFileType();

  private RitualFileType() {
    super(RitualLanguage.INSTANCE);
  }

  @Override public String getName() { return "Ritual"; }
  @Override public String getDescription() { return "Ritual program"; }
  @Override public String getDefaultExtension() { return "rit"; }
  @Override public Icon getIcon() { return ICON; }
}
