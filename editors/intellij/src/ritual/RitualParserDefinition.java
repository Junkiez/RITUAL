package ritual;

import com.intellij.extapi.psi.ASTWrapperPsiElement;
import com.intellij.extapi.psi.PsiFileBase;
import com.intellij.lang.ASTNode;
import com.intellij.lang.ParserDefinition;
import com.intellij.lang.PsiParser;
import com.intellij.lexer.Lexer;
import com.intellij.openapi.fileTypes.FileType;
import com.intellij.openapi.project.Project;
import com.intellij.psi.FileViewProvider;
import com.intellij.psi.PsiElement;
import com.intellij.psi.PsiFile;
import com.intellij.psi.tree.IFileElementType;
import com.intellij.psi.tree.TokenSet;

/**
 * IntelliJ wants a parser for comments, brackets and running. This one makes a file a plain
 * list of its parts: only the compiler knows the rest.
 */
public final class RitualParserDefinition implements ParserDefinition {
  private static final IFileElementType FILE = new IFileElementType(RitualLanguage.INSTANCE);

  @Override public Lexer createLexer(Project project) { return new RitualLexer(); }
  @Override public IFileElementType getFileNodeType() { return FILE; }
  @Override public TokenSet getCommentTokens() { return TokenSet.create(Kind.COMMENT.token); }
  @Override public TokenSet getStringLiteralElements() { return TokenSet.create(Kind.WORDS.token); }
  @Override public PsiElement createElement(ASTNode node) { return new ASTWrapperPsiElement(node); }
  @Override public PsiFile createFile(FileViewProvider provider) { return new RitualFile(provider); }

  @Override
  public PsiParser createParser(Project project) {
    return (root, builder) -> {
      var file = builder.mark();
      while (!builder.eof()) builder.advanceLexer();
      file.done(root);
      return builder.getTreeBuilt();
    };
  }

  public static final class RitualFile extends PsiFileBase {
    RitualFile(FileViewProvider provider) {
      super(provider, RitualLanguage.INSTANCE);
    }

    @Override public FileType getFileType() { return RitualFileType.INSTANCE; }
  }
}
