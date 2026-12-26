package ritual;

import com.intellij.lexer.Lexer;
import com.intellij.openapi.editor.HighlighterColors;
import com.intellij.openapi.editor.colors.TextAttributesKey;
import com.intellij.openapi.fileTypes.SyntaxHighlighter;
import com.intellij.openapi.fileTypes.SyntaxHighlighterBase;
import com.intellij.openapi.fileTypes.SyntaxHighlighterFactory;
import com.intellij.openapi.project.Project;
import com.intellij.openapi.vfs.VirtualFile;
import com.intellij.psi.TokenType;
import com.intellij.psi.tree.IElementType;

public final class RitualHighlighter extends SyntaxHighlighterBase {
  @Override
  public Lexer getHighlightingLexer() {
    return new RitualLexer();
  }

  @Override
  public TextAttributesKey[] getTokenHighlights(IElementType type) {
    return pack(type instanceof Kind.Token t ? t.kind.color : type == TokenType.BAD_CHARACTER ? HighlighterColors.BAD_CHARACTER : null);
  }

  public static final class Factory extends SyntaxHighlighterFactory {
    @Override
    public SyntaxHighlighter getSyntaxHighlighter(Project project, VirtualFile file) {
      return new RitualHighlighter();
    }
  }
}
