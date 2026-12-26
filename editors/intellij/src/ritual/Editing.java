package ritual;

import com.intellij.application.options.IndentOptionsEditor;
import com.intellij.application.options.SmartIndentOptionsEditor;
import com.intellij.codeInsight.editorActions.SimpleTokenSetQuoteHandler;
import com.intellij.lang.BracePair;
import com.intellij.lang.Commenter;
import com.intellij.lang.Language;
import com.intellij.lang.PairedBraceMatcher;
import com.intellij.openapi.editor.Editor;
import com.intellij.openapi.project.Project;
import com.intellij.psi.PsiFile;
import com.intellij.psi.codeStyle.CommonCodeStyleSettings;
import com.intellij.psi.codeStyle.LanguageCodeStyleSettingsProvider;
import com.intellij.psi.codeStyle.lineIndent.LineIndentProvider;
import com.intellij.psi.tree.IElementType;

/** What happens while somebody types. */
public final class Editing {
  private Editing() {}

  public static final class Comments implements Commenter {
    @Override public String getLineCommentPrefix() { return "// "; }
    @Override public String getBlockCommentPrefix() { return "/*"; }
    @Override public String getBlockCommentSuffix() { return "*/"; }
    @Override public String getCommentedBlockCommentPrefix() { return null; }
    @Override public String getCommentedBlockCommentSuffix() { return null; }
  }

  public static final class Braces implements PairedBraceMatcher {
    private static final BracePair[] PAIRS = {
      new BracePair(Kind.bracket('{'), Kind.bracket('}'), true),
      new BracePair(Kind.bracket('('), Kind.bracket(')'), false),
      new BracePair(Kind.bracket('['), Kind.bracket(']'), false),
    };

    @Override public BracePair[] getPairs() { return PAIRS; }
    @Override public boolean isPairedBracesAllowedBeforeType(IElementType left, IElementType next) { return true; }
    @Override public int getCodeConstructStart(PsiFile file, int brace) { return brace; }
  }

  public static final class Quotes extends SimpleTokenSetQuoteHandler {
    public Quotes() {
      super(Kind.WORDS.token);
    }
  }

  /** A new line is as far to the right as the one before, plus one step after an open bracket. */
  public static final class Indent implements LineIndentProvider {
    @Override
    public String getLineIndent(Project project, Editor editor, Language language, int offset) {
      CharSequence text = editor.getDocument().getImmutableCharSequence();
      int last = offset - 1; // the last letter before this line
      while (last >= 0 && text.charAt(last) != '\n') last--;
      while (last >= 0 && Character.isWhitespace(text.charAt(last))) last--;
      if (last < 0) return "";
      int start = last;
      while (start > 0 && text.charAt(start - 1) != '\n') start--;
      int from = start;
      while (from <= last && (text.charAt(from) == ' ' || text.charAt(from) == '\t')) from++;
      String indent = text.subSequence(start, from).toString();
      while (offset < text.length() && (text.charAt(offset) == ' ' || text.charAt(offset) == '\t')) offset++;
      boolean open = "({[".indexOf(text.charAt(last)) >= 0, closes = offset < text.length() && ")}]".indexOf(text.charAt(offset)) >= 0;
      String step = "  ";
      if (open && !closes) return indent + step;
      if (closes && !open && indent.endsWith(step)) return indent.substring(step.length());
      return indent;
    }

    @Override
    public boolean isSuitableFor(Language language) {
      return language == RitualLanguage.INSTANCE;
    }
  }

  public static final class Style extends LanguageCodeStyleSettingsProvider {
    @Override public Language getLanguage() { return RitualLanguage.INSTANCE; }
    @Override public String getCodeSample(SettingsType type) { return RitualColorsPage.SAMPLE; }
    @Override public IndentOptionsEditor getIndentOptionsEditor() { return new SmartIndentOptionsEditor(); }

    @Override
    protected void customizeDefaults(CommonCodeStyleSettings settings, CommonCodeStyleSettings.IndentOptions indent) {
      indent.INDENT_SIZE = indent.TAB_SIZE = indent.CONTINUATION_INDENT_SIZE = 2;
    }
  }
}
