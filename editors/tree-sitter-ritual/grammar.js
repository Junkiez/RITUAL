// Tree-sitter grammar for ritual, used for editor highlighting. The compiler
// has its own parser (compiler/parser.go); this one is deliberately lenient.
// After a change, run: npx tree-sitter-cli generate --abi 14

const commaSep = (rule) => optional(seq(rule, repeat(seq(",", rule)), optional(",")));

const BINARY = [
  ["??", 1], ["||", 1], ["&&", 2], ["|", 3], ["^", 4], ["&", 5],
  ["===", 6], ["!==", 6], ["==", 6], ["!=", 6], ["<>", 6],
  ["<", 7], [">", 7], ["<=", 7], [">=", 7],
  ["<<", 8], [">>", 8], [">>>", 8],
  ["+", 9], ["-", 9], ["*", 10], ["/", 10], ["%", 10],
];
const UNARY = 11, POWER = 12, POSTFIX = 13;

module.exports = grammar({
  name: "ritual",
  word: ($) => $.identifier,
  extras: ($) => [/\s/, "\uFEFF", $.comment],
  // (a) can be a value, the parameter of a function, or a handler: salvage (why) { }
  conflicts: ($) => [[$.expression, $.parameter], [$.expression, $.parameter, $._handler], [$.block, $.tome]],
  supertypes: ($) => [$.expression, $.statement],

  rules: {
    program: ($) => repeat(choice($.function_declaration, $.sigil_declaration, $.host_declaration, $.glyph_declaration, $.runes_declaration, $.archetype_declaration, $.spirit_declaration,
      $.enchantment_declaration, $.ward_declaration, $.curse, $.import_declaration, $._revealed, $.statement)),

    _revealed: ($) => seq("reveal", choice($.glyph_declaration, $.runes_declaration, $.spirit_declaration, $.enchantment_declaration, $.ward_declaration,
      $.variable_declaration)),
    import_declaration: ($) => prec.right(seq(
      "summon", "{", commaSep($.imported), "}", "from", field("path", $.string), optional(";"))),
    imported: ($) => seq(field("name", $.identifier), optional(seq("as", field("alias", $.identifier)))),

    comment: () => token(choice(/\/\/[^\n]*/, /\/\*[^*]*\*+([^/*][^*]*\*+)*\//)),

    // ---- Functions ----

    function_declaration: ($) => seq(
      repeat($.charm), optional("reveal"), "ritual", field("name", $.identifier), optional($.type_parameters), field("parameters", $.parameters),
      optional($.type_annotation), optional($.falters), field("body", $.block)),
    // <T, U>
    type_parameters: ($) => seq("<", commaSep(alias($.identifier, $.type_identifier)), ">"),
    // An operator for archetypes.
    sigil_declaration: ($) => seq(
      repeat($.charm), "sigil", field("name", $.sigil), field("parameters", $.parameters),
      optional($.type_annotation), optional($.falters), field("body", $.block)),
    sigil: () => choice("+", "-", "*", "/", "%", "@", "<", "<=", ">=", "<>", "#"),
    falters: ($) => seq("falters", $.type),

    host_declaration: ($) => prec.right(seq(
      repeat($.charm), "summon", optional("distant"), "ritual", field("name", $.identifier), field("parameters", $.parameters),
      optional($.type_annotation), optional($.falters), optional(seq("from", field("module", $.string))), optional(";"))),

    enchantment_declaration: ($) => seq(
      "enchantment", field("name", $.identifier), optional(field("parameters", $.parameters)), field("body", $.block)),
    curse: ($) => seq("curse", $._condition, $.statement),
    ward_declaration: ($) => seq(
      "ward", field("name", $.identifier), optional(field("parameters", $.parameters)), optional($.falters), field("body", $.block)),
    charm: ($) => seq("@", field("name", $.identifier), optional($.arguments)),

    glyph_declaration: ($) => seq("glyph", field("name", $.identifier), "{", commaSep($.glyph_value), "}"),
    glyph_value: ($) => $.identifier,
    // runes ones(x: int): int { local.get x i32.popcnt }
    runes_declaration: ($) => seq("runes", field("name", $.identifier), field("parameters", $.parameters), $.type_annotation,
      "{", repeat(choice($.instruction, $.identifier, $.number, "-")), "}"),
    instruction: () => token(/[a-z][a-z0-9]*\.[a-z][a-z0-9_]*/),

    archetype_declaration: ($) => seq(repeat($.charm), optional("reveal"), "archetype", field("name", $.identifier), "{", commaSep($.field), "}"),
    field: ($) => seq(field("name", $.identifier), optional($.type_annotation)),

    // spirit Shape { Circle, Box }
    spirit_declaration: ($) => seq("spirit", field("name", $.identifier), "{", commaSep(alias($.identifier, $.type_identifier)), "}"),

    parameters: ($) => seq("(", commaSep($.parameter), ")"),
    parameter: ($) => seq(field("name", $.identifier), optional($.type_annotation)),
    type_annotation: ($) => seq(":", $.type),
    type: ($) => prec.right(seq(choice("number", "thuth", "words", "void", "falters", alias($.identifier, $.type_identifier), $._tome_type), repeat(choice("?", seq("[", repeat(","), "]"))))),

    _tome_type: ($) => seq(alias("tome", $.type_identifier), "<", $.type, ",", $.type, ">"),

    // ---- Statements ----

    statement: ($) => choice(
      $.variable_declaration, $.block, $.if_statement, $.divine_statement, $.chant_statement, $.do_statement,
      $.return_statement, $.break_statement, $.doom_statement,
      $.falter_statement, $.bury_statement,
      $.continue_statement, $.expression_statement, $.empty_statement),

    block: ($) => prec.dynamic(1, seq("{", repeat($.statement), "}")), // rather than an empty tome
    empty_statement: () => ";",
    expression_statement: ($) => prec.right(seq($.expression, optional(";"))),
    variable_declaration: ($) => prec.right(seq($._declarators, optional(";"))),
    _declarators: ($) => prec.right(seq(
      choice("mortal", "immortal"), $.declarator, repeat(seq(",", $.declarator)))),
    declarator: ($) => prec.right(seq(
      field("name", $.identifier), optional($.type_annotation),
      optional(seq("=", field("value", $.expression))))),

    if_statement: ($) => prec.right(seq(
      "ask", choice($._condition, seq("(", "immortal", field("name", $.identifier), ":=", $.expression, ")")), $.statement, optional(seq("else", $.statement)))),
    // divine (shape) { Circle c => give c.r; "a", "b" => { } else => { } }
    divine_statement: ($) => seq("divine", $._condition, "{", repeat($.case), "}"),
    case: ($) => seq(choice("else", seq(
      $._case_value, repeat(seq(",", $._case_value)), optional(field("name", $.identifier)))), "=>", $.statement),
    _case_value: ($) => choice(alias($.identifier, $.type_identifier), $.void, $.string, $.number, $.true, $.false,
      alias($._negative, $.unary_expression), alias($._glyph_path, $.member_expression)),
    _negative: ($) => seq("-", $.number),
    _glyph_path: ($) => seq(field("object", $.identifier), ".", field("property", alias($.identifier, $.property_identifier))),
    void: () => "void",
    chant_statement: ($) => seq(repeat($.charm), "chant", choice(
      $.block,
      seq($._condition, $.statement),
      seq("(", $._loop_clauses, ")", $.statement),
      seq("(", $._loop_over, ")", $.statement))),
    _loop_clauses: ($) => seq(
      optional(choice(alias($._declarators, $.variable_declaration), $.expression)), ";",
      optional($.expression), ";", optional($.expression)),
    _loop_over: ($) => seq(
      choice("mortal", "immortal"), optional(seq(field("index", $.identifier), optional($.type_annotation), ",")),
      field("name", $.identifier), optional($.type_annotation), choice("of", ":="), $.expression),
    do_statement: ($) => prec.right(seq("do", $.statement, "chant", $._condition, optional(";"))),
    _condition: ($) => seq("(", $.expression, ")"),
    return_statement: ($) => prec.right(seq("give", optional($.expression), optional(";"))),
    doom_statement: ($) => prec.right(seq("doom", $.expression, optional(";"))),
    falter_statement: ($) => prec.right(seq("falter", $.expression, optional(";"))),
    bury_statement: ($) => seq("bury", $.statement),
    break_statement: () => prec.right(seq("banish", optional(";"))),
    continue_statement: () => prec.right(seq("continue", optional(";"))),

    // ---- Expressions ----

    expression: ($) => choice(
      $.identifier, $.number, $.string, $.template_string, $.true, $.false, $.void, $.is_expression, $.array, $.tome, $.archetype, $.unleash,
      $.parenthesized_expression, $.unary_expression, $.update_expression, $.binary_expression,
      $.ternary_expression, $.assignment_expression, $.call_expression, $.member_expression,
      $.index_expression, $.salvage_expression, $.pipeline_expression, $.coven_expression, $.lambda),

    // x => x + 1, (x, i) => x * i
    lambda: ($) => prec.right(-3, seq(
      choice(alias($._lambda_name, $.parameter), alias($._lambda_parameters, $.parameters)), "=>", field("body", $.expression))),
    _lambda_name: ($) => field("name", $.identifier),
    _lambda_parameters: ($) => prec.dynamic(1, seq("(", commaSep($.parameter), ")")),

    parenthesized_expression: ($) => seq("(", $.expression, ")"),
    array: ($) => seq("[", commaSep($.expression), "]"),

    // { "gold": 3, [name]: 5 }
    tome: ($) => seq("{", commaSep($.entry), "}"),
    entry: ($) => seq(choice($.string, $.number, seq("[", $.expression, "]")), ":", $.expression),

    unleash: () => seq("unleash", "(", ")"),
    archetype: ($) => seq("evoke", field("name", $.identifier), "{", commaSep($.field_value), "}"),
    field_value: ($) => choice(
      field("shorthand", $.identifier),
      seq(field("name", alias($.identifier, $.property_identifier)), ":", $.expression)),

    // x |> double |> add(2) |> (n => n * 2)
    pipeline_expression: ($) => prec.left(-1, seq($.expression, "|>", $.expression)),

    salvage_expression: ($) => prec.left(-1, seq($.expression, "salvage", choice(
      $.block,
      $._handler,
      $.expression))),
    _handler: ($) => prec.dynamic(1, seq("(", field("reason", $.identifier), ")", $.block)),
    coven_expression: ($) => prec.right(-2, seq(
      choice("coven", "clash"), optional(field("limit", choice($.number, $.identifier))), choice(
        $.block,
        seq("(", $._loop_over, ")", choice($.block, $.expression))))),

    assignment_expression: ($) => prec.right(-2, seq(
      choice($.identifier, $.index_expression, $.member_expression),
      choice("=", "+=", "-=", "*=", "/=", "%=", "**=", "&=", "|=", "^=", "<<=", ">>=", ">>>="),
      $.expression)),
    ternary_expression: ($) => prec.right(0, seq($.expression, "?", $.expression, ":", $.expression)),
    binary_expression: ($) => choice(
      ...BINARY.map(([op, p]) => prec.left(p, seq($.expression, op, $.expression))),
      prec.left(10, seq($.expression, alias($._times, "@"), $.expression)),
      prec.left(10, seq($.expression, alias($._hash, "#"), $.expression)),
      prec.right(POWER, seq($.expression, "**", $.expression))),
    // Multiplies matrices. At the start of a line, "@" is an enchantment instead.
    _times: () => token.immediate(prec(2, /[ \t]*@/)),
    // At the start of a line, "#" belongs to what follows.
    _hash: () => token.immediate(prec(2, /[ \t]*#/)),
    is_expression: ($) => prec.left(6, seq($.expression, "is", alias($.identifier, $.type_identifier))),
    unary_expression: ($) => prec(UNARY, seq(choice("-", "+", "!", "~", "#"), $.expression)),
    update_expression: ($) => choice(
      prec(UNARY, seq(choice("++", "--"), $.expression)),
      prec(POSTFIX, seq($.expression, choice("++", "--")))),

    call_expression: ($) => prec(POSTFIX, seq(
      field("function", choice($.expression, alias("reveal", $.identifier))), field("arguments", $.arguments))), // reveal(json, text)
    arguments: ($) => seq("(", commaSep($.expression), ")"),
    member_expression: ($) => prec(POSTFIX, seq(
      field("object", $.expression), ".", field("property", alias($.identifier, $.property_identifier)))),
    index_expression: ($) => prec(POSTFIX, seq($.expression, "[", $.expression, repeat(seq(",", $.expression)), "]")),

    identifier: () => /[\p{L}_$][\p{L}\p{Nd}_$]*/u,
    true: () => "yes",
    false: () => "no",
    number: () => token(choice(
      /0[xX][0-9a-fA-F_]+/, /0[oO][0-7_]+/, /0[bB][01_]+/,
      /([0-9][0-9_]*\.?[0-9_]*|\.[0-9][0-9_]*)([eE][+-]?[0-9_]+)?/)),

    string: ($) => choice(
      seq('"', repeat(choice(alias(token.immediate(prec(1, /[^"\\\n]+/)), $.string_fragment), $.escape_sequence)), token.immediate('"')),
      seq("'", repeat(choice(alias(token.immediate(prec(1, /[^'\\\n]+/)), $.string_fragment), $.escape_sequence)), token.immediate("'"))),
    template_string: ($) => seq(
      "`",
      repeat(choice(
        alias(token.immediate(prec(1, /[^`\\$]+/)), $.string_fragment),
        alias(token.immediate("$"), $.string_fragment),
        $.escape_sequence,
        $.template_substitution)),
      token.immediate("`")),
    template_substitution: ($) => seq(token.immediate("${"), $.expression, "}"),
    escape_sequence: () => token.immediate(/\\(u\{[0-9a-fA-F]+\}|u[0-9a-fA-F]{4}|x[0-9a-fA-F]{2}|\r\n|[^xu])/),
  },
});
