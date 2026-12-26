package ritual;

import com.intellij.openapi.editor.colors.TextAttributesKey;
import com.intellij.openapi.fileTypes.SyntaxHighlighter;
import com.intellij.openapi.options.colors.AttributesDescriptor;
import com.intellij.openapi.options.colors.ColorDescriptor;
import com.intellij.openapi.options.colors.ColorSettingsPage;
import java.util.Arrays;
import java.util.Map;
import javax.swing.Icon;

/** Settings | Editor | Color Scheme | Ritual. */
public final class RitualColorsPage implements ColorSettingsPage {
  static final String SAMPLE = """
    // A candle burns until it has nothing left.
    summon ritual now(): number;
    archetype Candle { color: words, height, lit: thuth }
    runes Phase { Dawn, Dusk }

    @relic
    reveal ritual burn(c: Candle, hours): number falters words {
      ask (hours > c.height) falter `the ${c.color} candle went out\\n`;
      c.height -= hours;
      give Math.max(c.height, 0);
    }

    immortal candle = evoke Candle { color: "red", height: 5, lit: yes };
    mortal phase = Phase.Dawn;
    curse (candle.height < 1) { phase = Phase.Dusk; }
    chant (immortal hours := [2, 2]) candle |> (c => burn(c, hours) salvage 0) |> tell;
    """;

  @Override public String getDisplayName() { return "Ritual"; }
  @Override public Icon getIcon() { return RitualFileType.ICON; }
  @Override public SyntaxHighlighter getHighlighter() { return new RitualHighlighter(); }
  @Override public String getDemoText() { return SAMPLE; }
  @Override public Map<String, TextAttributesKey> getAdditionalHighlightingTagToDescriptorMap() { return null; }
  @Override public ColorDescriptor[] getColorDescriptors() { return ColorDescriptor.EMPTY_ARRAY; }

  @Override
  public AttributesDescriptor[] getAttributeDescriptors() {
    return Arrays.stream(Kind.values()).map(k -> new AttributesDescriptor(k.title, k.color)).toArray(AttributesDescriptor[]::new);
  }
}
