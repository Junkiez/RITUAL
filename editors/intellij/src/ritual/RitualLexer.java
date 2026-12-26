package ritual;

import com.intellij.lexer.LexerBase;
import com.intellij.psi.TokenType;
import com.intellij.psi.tree.IElementType;
import java.util.List;

/** Gives the parts that Colors finds, and what is between them. */
public final class RitualLexer extends LexerBase {
  private CharSequence buffer = "";
  private int offset, end; // where this began, and will end
  private List<Colors.Part> parts = List.of();
  private int index; // of the part at or after "at"
  private int at;

  // Only the start of a file has the state 0, so the editor always reads from there.
  @Override
  public void start(CharSequence buffer, int startOffset, int endOffset, int initialState) {
    this.buffer = buffer;
    offset = at = startOffset;
    end = endOffset;
    index = 0;
    parts = new Colors(buffer.subSequence(startOffset, endOffset)).parts;
  }

  private boolean onPart() {
    return index < parts.size() && offset + parts.get(index).from() == at;
  }

  @Override
  public int getState() {
    return at == offset ? 0 : index < parts.size() ? parts.get(index).state() : 1;
  }

  @Override
  public IElementType getTokenType() {
    if (at >= end) return null;
    if (onPart()) {
      Kind kind = parts.get(index).kind();
      char c = buffer.charAt(at);
      return kind == Kind.PUNCTUATION && Kind.BRACKETS.indexOf(c) >= 0 ? Kind.bracket(c) : kind.token;
    }
    return Character.isWhitespace(buffer.charAt(at)) ? TokenType.WHITE_SPACE : TokenType.BAD_CHARACTER;
  }

  @Override public int getTokenStart() { return at; }

  @Override
  public int getTokenEnd() {
    if (onPart()) return offset + parts.get(index).to();
    int stop = index < parts.size() ? offset + parts.get(index).from() : end, to = at;
    if (to >= stop) return to;
    boolean space = Character.isWhitespace(buffer.charAt(at));
    while (to < stop && Character.isWhitespace(buffer.charAt(to)) == space) to++;
    return to;
  }

  @Override
  public void advance() {
    int to = getTokenEnd();
    if (onPart()) index++;
    at = to;
  }

  @Override public CharSequence getBufferSequence() { return buffer; }
  @Override public int getBufferEnd() { return end; }
}
