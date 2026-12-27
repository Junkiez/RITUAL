; When several patterns match the same node, the last one wins.

(identifier) @variable
(property_identifier) @property

(comment) @comment
(number) @number
[(true) (false)] @boolean
(void) @constant.builtin
[(string) (template_string)] @string
(escape_sequence) @string.escape

(type) @type.builtin
(type_identifier) @type
((type_identifier) @type.builtin
  (#any-of? @type.builtin "artifact" "vision" "packed" "neighbours" "scene" "int" "float" "half" "byte" "tiny" "vector" "matrix" "cube" "float2" "float3" "float4" "float4x4" "tome"))

; Themes without these finer names use their "keyword" color.
["ask" "bury" "chant" "clash" "continue" "coven" "divine" "do" "else" "is" "evoke" "as" "from" "of" "salvage"] @keyword.control
["banish" "falter" "give"] @keyword.return
["archetype" "ritual" "glyph" "runes" "sigil" "spirit"] @keyword.declaration
["distant" "falters" "reveal" "summon"] @keyword.modifier
"immortal" @keyword.immortal
"mortal" @keyword.mortal
["enchantment" "unleash" "ward"] @keyword.enchantment
["curse" "doom"] @keyword.curse

[
  "=" ":=" "=>" "+=" "-=" "*=" "/=" "%=" "**=" "&=" "|=" "^=" "<<=" ">>=" ">>>="
  "+" "-" "*" "/" "%" "**" "++" "--"
  "==" "===" "!=" "!==" "<" "<=" ">" ">=" "<>" "#"
  "|>" "&&" "||" "??" "!" "&" "|" "^" "~" "<<" ">>" ">>>"
] @operator

[";" "," "." ":"] @punctuation.delimiter
["(" ")" "[" "]" "{" "}"] @punctuation.bracket

(binary_expression
  "@" @operator)
(ternary_expression
  ["?" ":"] @operator)

(template_substitution
  "${" @punctuation.special
  "}" @punctuation.special) @embedded

; Glyph. Phase.Dawn is recognized by its capital letter.
(glyph_declaration
  name: (identifier) @type)
(glyph_value (identifier) @constant)
(member_expression
  object: (identifier) @type
  property: (property_identifier) @constant
  (#match? @type "^[A-Z].*[a-z]"))

; Archetypes
(archetype_declaration
  name: (identifier) @type)
(archetype
  name: (identifier) @type)
((archetype
  name: (identifier) @type.builtin)
  (#any-of? @type.builtin "artifact" "vision" "packed"))
(spirit_declaration
  name: (identifier) @type)
(field
  name: (identifier) @property)

; Constants and built-in objects
((identifier) @constant
  (#match? @constant "^[A-Z][A-Z0-9_]+$"))
((identifier) @constant.builtin
  (#any-of? @constant.builtin "NaN" "Infinity"))
(member_expression
  object: (identifier) @variable.special
  (#any-of? @variable.special "Math" "console"))
(member_expression
  property: (property_identifier) @constant
  (#any-of? @constant "PI" "E" "SQRT2" "LN2" "LN10"))

; float[2, 3] makes a matrix.
(index_expression
  . (identifier) @type.builtin
  (#any-of? @type.builtin "int" "float" "half" "byte" "tiny" "vector" "matrix" "cube"))

; Functions
(parameter
  name: (identifier) @variable.parameter)
(function_declaration
  name: (identifier) @function)
(host_declaration
  name: (identifier) @function)
(runes_declaration
  name: (identifier) @function)
(instruction) @function.builtin
(enchantment_declaration
  name: (identifier) @function)
(ward_declaration
  name: (identifier) @function)
(charm
  "@" @attribute
  name: (identifier) @attribute)
(call_expression
  function: (identifier) @function)
((call_expression
  function: (identifier) @function.builtin)
  (#any-of? @function.builtin "range" "slumber" "tell" "mirror" "behold" "imprint" "reveal" "String" "Number" "isNaN"
    "exp" "log" "sqrt" "tanh" "sigmoid" "relu" "abs" "softmax" "logSoftmax" "sum" "mean" "max" "min" "argmax" "transpose"
    "sin" "cos" "erf" "floor" "round" "clamp" "gelu" "silu" "softplus" "elu" "leakyRelu" "dropout" "crossEntropy"
    "equal" "where" "join" "take" "permute" "uniform" "normal" "gradient" "zeros" "descend" "adam"
    "transmute" "condense" "clip" "toUtf8" "fromUtf8" "attention" "past" "rotate" "layerNorm" "rmsNorm"
    "convolve" "pool" "poolMean" "einsum" "cumsum" "topK" "smoothstep" "recall" "pack" "unpack"
    "float2" "float3" "float4" "float4x4" "dot" "length" "distance" "normalize" "cross" "mix" "reflect"
    "translation" "scaling" "rotation" "lookAt" "perspective" "inverse" "share" "neighbours" "scene"
    "floats" "halves" "ints" "bytes" "tinies" "numbers" "matrix" "toHex" "fromHex"))
(call_expression
  function: (member_expression
    property: (property_identifier) @function))
; imprint(json, value) and reveal(json, text)
((call_expression
  function: (identifier) @function.builtin
  arguments: (arguments . (identifier) @constant.builtin))
  (#any-of? @function.builtin "imprint" "reveal")
  (#any-of? @constant.builtin "json" "toml" "csv" "safetensors"))

; What a pipeline goes through: x |> double |> Math.sqrt
(pipeline_expression
  "|>" (identifier) @function)
(pipeline_expression
  "|>" (member_expression
    property: (property_identifier) @function))

; The operator that a sigil declares, also "@".
(sigil) @operator
