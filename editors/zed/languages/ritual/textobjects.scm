(comment)+ @comment.around

(function_declaration
  body: (block
    "{"
    (_)* @function.inside
    "}")) @function.around
