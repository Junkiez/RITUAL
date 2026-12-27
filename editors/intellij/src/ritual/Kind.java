package ritual;

import static com.intellij.openapi.editor.DefaultLanguageHighlighterColors.*;

import com.intellij.openapi.editor.colors.TextAttributesKey;
import com.intellij.psi.tree.IElementType;

/** What a part of a program is. Each has a color of its own; the second one is for themes that do not know Ritual. */
public enum Kind {
  CONTROL("Keywords//ask, chant and others", KEYWORD),
  RETURN("Keywords//give, falter, banish", KEYWORD),
  DECLARATION("Keywords//ritual, archetype and other declarations", KEYWORD),
  MODIFIER("Keywords//reveal, summon and others", KEYWORD),
  IMMORTAL("Keywords//immortal", KEYWORD),
  MORTAL("Keywords//mortal", KEYWORD),
  ENCHANTMENT("Keywords//enchantment, ward, unleash", KEYWORD),
  CURSE("Keywords//curse, doom", KEYWORD),
  BOOLEAN("Values//yes, no", KEYWORD),
  BUILTIN("Values//void and names of formats", KEYWORD),
  NUMBER("Values//Number", com.intellij.openapi.editor.DefaultLanguageHighlighterColors.NUMBER),
  CONSTANT("Values//Value of a glyph or constant", com.intellij.openapi.editor.DefaultLanguageHighlighterColors.CONSTANT),
  WORDS("Values//Words", STRING),
  ESCAPE("Values//Escape in words", VALID_STRING_ESCAPE),
  HOLE("Values//${ } in words", VALID_STRING_ESCAPE),
  TYPE_BUILTIN("Names//Type of the language", KEYWORD),
  TYPE("Names//Type", CLASS_NAME),
  SPECIAL("Names//Math", PREDEFINED_SYMBOL),
  FUNCTION("Names//Ritual", FUNCTION_CALL),
  PARAMETER("Names//Parameter", com.intellij.openapi.editor.DefaultLanguageHighlighterColors.PARAMETER),
  PROPERTY("Names//Field", INSTANCE_FIELD),
  CHARM("Names//@charm", METADATA),
  NAME("Names//Variable", IDENTIFIER),
  COMMENT("Comment", LINE_COMMENT),
  OPERATOR("Operator", OPERATION_SIGN),
  PUNCTUATION("Brackets and punctuation", BRACES);

  public final String title;
  public final TextAttributesKey color;
  public final IElementType token = new Token(this, name());

  Kind(String title, TextAttributesKey fallback) {
    this.title = title;
    this.color = TextAttributesKey.createTextAttributesKey("RITUAL_" + name(), fallback);
  }

  /** The type of a token. Brackets have several, so that they can be matched. */
  public static final class Token extends IElementType {
    public final Kind kind;

    Token(Kind kind, String name) {
      super("RITUAL_" + name, RitualLanguage.INSTANCE);
      this.kind = kind;
    }
  }

  public static final String BRACKETS = "(){}[]";
  private static final Token[] BRACKET = new Token[BRACKETS.length()];
  static {
    for (int i = 0; i < BRACKET.length; i++) BRACKET[i] = new Token(PUNCTUATION, BRACKETS.substring(i, i + 1));
  }

  public static IElementType bracket(char c) {
    return BRACKET[BRACKETS.indexOf(c)];
  }
}
