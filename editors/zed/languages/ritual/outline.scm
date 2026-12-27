(function_declaration
  "ritual" @context
  name: (_) @name
  parameters: (parameters
    "(" @context
    ")" @context)) @item

(sigil_declaration
  "sigil" @context
  name: (_) @name
  parameters: (_) @context) @item

(enchantment_declaration
  "enchantment" @context
  name: (_) @name) @item

(ward_declaration
  "ward" @context
  name: (_) @name) @item

(glyph_declaration
  "glyph" @context
  name: (_) @name) @item

(archetype_declaration
  "archetype" @context
  name: (_) @name) @item

(spirit_declaration
  "spirit" @context
  name: (_) @name) @item

(host_declaration
  "summon" @context
  "distant"? @context
  "ritual" @context
  name: (_) @name) @item

(program
  (variable_declaration
    ["mortal" "immortal"] @context
    (declarator
      name: (identifier) @name) @item))
