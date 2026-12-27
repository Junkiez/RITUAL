package ritual;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * Finds out what each part of a program is, by the words next to it. This is the same as
 * playground/colors.js; change both. Neither has a parser, so both also work while a
 * program is not complete.
 */
final class Colors {
  record Part(int from, int to, Kind kind, int state) {}

  final List<Part> parts = new ArrayList<>();
  private final CharSequence text;
  private int depth; // of templates

  Colors(CharSequence text) {
    this.text = text;
    color(0, false);
  }

  private static final Map<String, Kind> KINDS = new HashMap<>();
  static {
    put(Kind.CONTROL, "ask bury chant clash continue coven divine do else is evoke as from of salvage");
    put(Kind.RETURN, "banish falter give");
    put(Kind.DECLARATION, "archetype glyph ritual runes sigil spirit");
    put(Kind.MODIFIER, "distant falters reveal summon");
    put(Kind.IMMORTAL, "immortal");
    put(Kind.MORTAL, "mortal");
    put(Kind.ENCHANTMENT, "enchantment unleash ward");
    put(Kind.CURSE, "curse doom");
    put(Kind.BOOLEAN, "yes no");
    put(Kind.BUILTIN, "void NaN Infinity");
    put(Kind.TYPE_BUILTIN, "number thuth words int float half byte tiny vector matrix cube float2 float3 float4 float4x4 tome artifact vision packed");
    put(Kind.SPECIAL, "Math console");
  }

  private static void put(Kind kind, String words) {
    for (String w : words.split(" ")) KINDS.put(w, kind);
  }

  private static final Set<String> FORMATS = Set.of("json", "toml", "csv", "safetensors");
  // What the next bracket holds after one of these.
  private static final Map<String, String> OPENS = Map.of("archetype", "fields", "evoke", "values", "glyph", "glyph",
    "ritual", "params", "runes", "params", "sigil", "params", "enchantment", "params", "ward", "params");

  private static final Pattern TOKEN = Pattern.compile(String.join("|",
    "(?<comment>//[^\\n]*|/\\*(?s:.*?)(?:\\*/|\\z))",
    "(?<text>\"(?:\\\\(?s:.)|[^\"\\\\\\n])*+\"?|'(?:\\\\(?s:.)|[^'\\\\\\n])*+'?)",
    "(?<number>\\b\\d[\\w.]*)",
    "(?<name>[\\p{L}_$][\\p{L}\\p{N}_$]*)",
    "(?<mark>[`{}()\\[\\]])",
    "(?<stop>[;,.])",
    "(?<sign>[-+*/%&|^=<>!?~#@:]+)"));
  private static final Pattern LAMBDA = Pattern.compile("\\([\\p{L}\\p{N}_$\\s,:<>\\[\\]?]*+\\)\\s*=>");
  private static final Pattern AFTER = Pattern.compile("\\s*(=>|\\S?)");
  private static final Pattern CHARM = Pattern.compile("\\s*(@\\w+(\\([^)]*\\))?\\s*)*");
  private static final Pattern ESCAPE = Pattern.compile("\\\\(?:u\\{?[\\da-fA-F]*\\}?|x[\\da-fA-F]{0,2}|(?s:.))");
  private static final Pattern STOP = Pattern.compile("\\\\(?s:.)|`|\\$\\{");

  private void add(int from, int to, Kind kind, int state) {
    if (from < to) parts.add(new Part(from, to, kind, state));
  }

  /** Inside ${ } in a template it starts at "from", and gives the place of the last bracket. */
  private int color(int from, boolean hole) {
    depth++;
    try {
      List<String> inside = new ArrayList<>(); // what each open bracket holds
      String next = ""; // what the next one will
      String before = "", earlier = ""; // the last two parts, without comments
      Matcher m = TOKEN.matcher(text);
      while (m.find(from)) {
        from = m.end();
        int at = m.start();
        // The editor may stop reading where the state is the same as it was before a change.
        int state = 1 + (31 * (31 * (31 * (31 * inside.hashCode() + next.hashCode()) + before.hashCode()) + earlier.hashCode()) + depth & 0x3fffffff);
        String found = m.group();
        if (m.group("comment") != null) {
          add(at, from, Kind.COMMENT, state);
          continue;
        }
        if (m.group("text") != null) words(at, from, state);
        else if (m.group("number") != null) add(at, from, Kind.NUMBER, state);
        else if (m.group("name") != null) {
          Matcher after = AFTER.matcher(text).region(from, Math.min(text.length(), from + 40));
          add(at, from, judge(found, before, earlier, after.lookingAt() ? after.group(1) : "", inside.isEmpty() ? "" : inside.getLast()), state);
          if (!before.equals(".") && OPENS.containsKey(found)) next = OPENS.get(found);
        } else if (found.equals("`")) from = template(at, state);
        else if (m.group("mark") != null) {
          if ("({[".contains(found)) {
            inside.add(found.equals("(") && LAMBDA.matcher(text).region(at, text.length()).lookingAt() ? "params" : next);
            next = "";
          } else if (found.equals("}") && hole && inside.isEmpty()) return at;
          else if (!inside.isEmpty()) inside.removeLast();
          add(at, from, Kind.PUNCTUATION, state);
        } else {
          if (found.equals(";")) next = "";
          // An "@" in front of a declaration is a charm.
          boolean charm = found.equals("@") && CHARM.matcher(text).region(lineStart(at), at).matches();
          // The second half of a ? b : c has a space in front, and the "?" of a type has none.
          boolean spaced = at == 0 || Character.isWhitespace(text.charAt(at - 1));
          boolean ofType = found.equals("?") && !spaced && (before.contains("]") || before.contains(">") || KINDS.get(before) == Kind.TYPE_BUILTIN || isUpper(before));
          add(at, from, charm ? Kind.CHARM : ofType ? Kind.TYPE_BUILTIN : m.group("stop") != null || found.equals(":") && !spaced ? Kind.PUNCTUATION : Kind.OPERATOR, state);
          earlier = before;
          before = charm ? "charm" : found;
          continue;
        }
        earlier = before;
        before = found;
      }
      return text.length();
    } finally {
      depth--;
    }
  }

  private int lineStart(int at) {
    while (at > 0 && text.charAt(at - 1) != '\n') at--;
    return at;
  }

  private static boolean isUpper(String s) {
    return !s.isEmpty() && s.charAt(0) >= 'A' && s.charAt(0) <= 'Z';
  }

  private static boolean oneOf(String chars, String s) {
    return s.isEmpty() || chars.contains(s);
  }

  private static Kind judge(String name, String before, String earlier, String after, String inside) {
    if (before.equals("charm")) return Kind.CHARM;
    if (before.equals(".")) {
      if (after.equals("(") || earlier.equals("Math") && !isUpper(name)) return Kind.FUNCTION;
      return name.matches("[A-Z][A-Z0-9_]*") || isUpper(earlier) && earlier.matches(".*[a-z].*") ? Kind.CONSTANT : Kind.PROPERTY;
    }
    boolean first = !before.isEmpty() && "({[,".contains(before);
    if (first && inside.equals("params") && !after.isEmpty() && ":,)".contains(after)) return Kind.PARAMETER;
    if (first && (inside.equals("fields") && !after.isEmpty() && ":,}".contains(after) || inside.equals("values") && after.equals(":"))) return Kind.PROPERTY;
    if (first && inside.equals("glyph")) return Kind.CONSTANT;
    if (before.equals("(") && (earlier.equals("imprint") || earlier.equals("reveal")) && FORMATS.contains(name)) return Kind.BUILTIN;
    Kind kind = KINDS.get(name);
    if (before.equals("ritual") || after.equals("(") && (name.equals("reveal") || name.equals("String") || name.equals("Number") || kind == Kind.TYPE_BUILTIN)) return Kind.FUNCTION;
    // These may be names as well.
    boolean variable = switch (name) {
      case "from" -> (before.isEmpty() || !"\"'}".contains(before.substring(0, 1))) && (after.isEmpty() || !"\"'".contains(after));
      case "half", "int", "float", "byte", "tiny" -> !Set.of(":", "<", ",", "|").contains(before) && !after.equals("[");
      default -> false;
    };
    if (kind != null && !variable) return kind;
    if (after.equals("=>") && (before.isEmpty() || !Character.isLetter(before.charAt(0)) && "_$".indexOf(before.charAt(0)) < 0) && !isUpper(name)) return Kind.PARAMETER;
    if (isUpper(name) && (name.length() == 1 || name.matches(".*[a-z].*"))) return Kind.TYPE;
    if (name.matches("[A-Z][A-Z0-9_]+")) return Kind.CONSTANT;
    return after.equals("(") || before.equals("|>") ? Kind.FUNCTION : Kind.NAME;
  }

  /** Words in quotes, where \n and the like have a color of their own. */
  private void words(int from, int to, int state) {
    Matcher m = ESCAPE.matcher(text).region(from, to);
    while (m.find()) {
      add(from, m.start(), Kind.WORDS, state);
      add(m.start(), from = m.end(), Kind.ESCAPE, state);
    }
    add(from, to, Kind.WORDS, state);
  }

  /** A template that starts at "from"; gives where it ends. */
  private int template(int from, int state) {
    Matcher m = STOP.matcher(text);
    for (int at = from + 1; m.find(at); ) {
      at = m.end();
      if (m.group().equals("`")) {
        words(from, at, state);
        return at;
      }
      if (!m.group().equals("${")) continue;
      words(from, m.start(), state);
      add(m.start(), at, Kind.HOLE, state);
      int end = color(at, true);
      if (end == text.length()) return end;
      add(end, end + 1, Kind.HOLE, state);
      from = at = end + 1;
    }
    words(from, text.length(), state);
    return text.length();
  }
}
