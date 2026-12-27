package expr

import (
	"fmt"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// The functions that the compiler puts into an expression.
//
// An expression cannot spell a name with a `$`, so it cannot reach them
// or have a name of its own that hides them.
const (
	viewName       = "$view"
	dictName       = "$dict"
	uniqueName     = "$unique"
	memberName     = "$in"
	operatorPrefix = "$"
)

// compared are the operators that the engine's own Compare answers.
var compared = map[syntax.Token]bool{
	syntax.EQL: true,
	syntax.NEQ: true,
	syntax.LT:  true,
	syntax.LE:  true,
	syntax.GT:  true,
	syntax.GE:  true,
}

// combined are the operators that sets and dicts have, and an int too.
var combined = map[syntax.Token]bool{
	syntax.MINUS:      true,
	syntax.PIPE:       true,
	syntax.AMP:        true,
	syntax.CIRCUMFLEX: true,
}

// hidden is the part of the environment that only the compiler can name.
var hidden = hiddenNames()

func hiddenNames() starlark.StringDict {
	names := starlark.StringDict{
		viewName:   starlark.NewBuiltin(viewName, hiddenView),
		dictName:   starlark.NewBuiltin(dictName, hiddenDict),
		uniqueName: starlark.NewBuiltin(uniqueName, hiddenDict),
		memberName: starlark.NewBuiltin(memberName, hiddenMember),
	}
	for op := range compared {
		name := operatorPrefix + op.String()
		names[name] = starlark.NewBuiltin(name, comparison(op))
	}
	for op := range combined {
		name := operatorPrefix + op.String()
		names[name] = starlark.NewBuiltin(name, combination(op))
	}
	return names
}

// withHidden adds the hidden names to an environment.
func withHidden(names starlark.StringDict) starlark.StringDict {
	out := make(starlark.StringDict, len(names)+len(hidden))
	for name, value := range names {
		out[name] = value
	}
	for name, value := range hidden {
		out[name] = value
	}
	return out
}

func hiddenView(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	return view(args[0]), nil
}

// comparison returns the function of one comparison operator.
func comparison(op syntax.Token) func(
	*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple,
) (starlark.Value, error) {
	return func(
		thread *starlark.Thread,
		fn *starlark.Builtin,
		args starlark.Tuple,
		kwargs []starlark.Tuple,
	) (starlark.Value, error) {
		answer, err := Compare(op, args[0], args[1])
		return starlark.Bool(answer), err
	}
}

// combination returns the function of one operator of sets and dicts.
func combination(op syntax.Token) func(
	*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple,
) (starlark.Value, error) {
	return func(
		thread *starlark.Thread,
		fn *starlark.Builtin,
		args starlark.Tuple,
		kwargs []starlark.Tuple,
	) (starlark.Value, error) {
		return binary(op, args[0], args[1])
	}
}

func hiddenMember(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	return member(args[0], args[1])
}

// hiddenDict makes a dict from a list of pairs.
//
// A dict that an expression writes out may give a key once. One that
// a comprehension makes may give it again, and the last value stays.
func hiddenDict(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	pairs := args[0].(*starlark.List)
	dict := starlark.NewDict(pairs.Len())
	for index := 0; index < pairs.Len(); index++ {
		pair := pairs.Index(index).(starlark.Tuple)
		key, err := align(dict, pair[0])
		if err != nil {
			return nil, err
		}
		size := dict.Len()
		if err := dict.SetKey(key, pair[1]); err != nil {
			return nil, err
		}
		if fn.Name() == uniqueName && dict.Len() == size {
			return nil, fmt.Errorf("duplicate key: %v", pair[0])
		}
	}
	return dict, nil
}

// rewrite gives an expression the semantics of this dialect.
//
// Where the interpreter counts a string in bytes or compares two values,
// the result asks the engine instead: `text[0]` becomes `$view(text)[0]`,
// and `amount > 0` becomes a call of `$>`. An expression cannot see
// the difference, except in the answer.
//
// It changes the tree that it gets, before the resolver sees it.
func rewrite(expr syntax.Expr) syntax.Expr {
	switch node := expr.(type) {
	case *syntax.ParenExpr:
		node.X = rewrite(node.X)
	case *syntax.UnaryExpr:
		if node.X != nil {
			node.X = rewrite(node.X)
		}
	case *syntax.BinaryExpr:
		return rewriteBinary(node)
	case *syntax.CondExpr:
		node.Cond = rewrite(node.Cond)
		node.True = rewrite(node.True)
		node.False = rewrite(node.False)
	case *syntax.IndexExpr:
		// A string names a member of a record, or a key that only
		// an equal string can match.
		named := isText(node.Y)
		node.X, node.Y = rewrite(node.X), rewrite(node.Y)
		if !named {
			node.X = viewed(node.X)
		}
	case *syntax.SliceExpr:
		node.X = viewed(rewrite(node.X))
		for _, bound := range []*syntax.Expr{
			&node.Lo, &node.Hi, &node.Step,
		} {
			if *bound != nil {
				*bound = rewrite(*bound)
			}
		}
	case *syntax.DotExpr:
		node.X = rewrite(node.X)
		if viewedAttribute(node.Name.Name) {
			node.X = viewed(node.X)
		}
	case *syntax.CallExpr:
		node.Fn = rewrite(node.Fn)
		rewriteAll(node.Args)
	case *syntax.ListExpr:
		rewriteAll(node.List)
	case *syntax.TupleExpr:
		rewriteAll(node.List)
	case *syntax.LambdaExpr:
		rewriteAll(node.Params)
		node.Body = rewrite(node.Body)
	case *syntax.DictExpr:
		return rewriteDict(node)
	case *syntax.Comprehension:
		return rewriteComprehension(node)
	}
	return expr
}

// rewriteAll rewrites each expression of a list in its place.
func rewriteAll(exprs []syntax.Expr) {
	for index, expr := range exprs {
		exprs[index] = rewrite(expr)
	}
}

// rewriteBinary rewrites the operands of an operator, and a comparison.
func rewriteBinary(node *syntax.BinaryExpr) syntax.Expr {
	if node.Op == syntax.EQ {
		// name=value: an argument, or a parameter with its default.
		node.Y = rewrite(node.Y)
		return node
	}
	// Only another string is equal to a string.
	text := isText(node.X) || isText(node.Y)
	node.X, node.Y = rewrite(node.X), rewrite(node.Y)
	switch {
	case compared[node.Op]:
		if !text {
			return call(node.OpPos, operatorPrefix+node.Op.String(),
				node.X, node.Y)
		}
	case node.Op == syntax.IN:
		if !text {
			return call(node.OpPos, memberName, node.X, node.Y)
		}
	case node.Op == syntax.NOT_IN:
		if !text {
			return &syntax.UnaryExpr{
				OpPos: node.OpPos,
				Op:    syntax.NOT,
				X:     call(node.OpPos, memberName, node.X, node.Y),
			}
		}
	case combined[node.Op]:
		if !isLiteral(node.X) && !isLiteral(node.Y) {
			return call(node.OpPos, operatorPrefix+node.Op.String(),
				node.X, node.Y)
		}
	}
	return node
}

// rewriteDict rewrites a dict that an expression writes out.
//
// The interpreter finds a key that comes twice, but not a decimal
// and an equal int. One entry has no other, and neither has a string.
func rewriteDict(node *syntax.DictExpr) syntax.Expr {
	texts := 0
	for _, item := range node.List {
		entry := item.(*syntax.DictEntry)
		if isText(entry.Key) {
			texts++
		}
		entry.Key, entry.Value = rewrite(entry.Key), rewrite(entry.Value)
	}
	if len(node.List)-texts < 2 {
		return node
	}
	pairs := make([]syntax.Expr, len(node.List))
	for index, item := range node.List {
		pairs[index] = pair(item.(*syntax.DictEntry))
	}
	return call(node.Lbrace, uniqueName, &syntax.ListExpr{
		Lbrack: node.Lbrace,
		List:   pairs,
		Rbrack: node.Rbrace,
	})
}

// rewriteComprehension rewrites a comprehension of a list or a dict.
//
// One that makes a dict becomes a list of pairs, which makes the dict.
func rewriteComprehension(node *syntax.Comprehension) syntax.Expr {
	for _, clause := range node.Clauses {
		switch clause := clause.(type) {
		case *syntax.ForClause:
			clause.X = rewrite(clause.X)
		case *syntax.IfClause:
			clause.Cond = rewrite(clause.Cond)
		}
	}
	entry, ok := node.Body.(*syntax.DictEntry)
	if !ok {
		node.Body = rewrite(node.Body)
		return node
	}
	entry.Key, entry.Value = rewrite(entry.Key), rewrite(entry.Value)
	node.Body = pair(entry)
	node.Curly = false
	return call(node.Lbrack, dictName, node)
}

// pair returns the key and the value of a dict's entry as a tuple.
func pair(entry *syntax.DictEntry) syntax.Expr {
	return &syntax.ParenExpr{
		Lparen: syntax.Start(entry.Key),
		X:      &syntax.TupleExpr{List: []syntax.Expr{entry.Key, entry.Value}},
		Rparen: syntax.End(entry.Value),
	}
}

// viewed returns the expression for the view of an operand.
func viewed(expr syntax.Expr) syntax.Expr {
	return call(syntax.Start(expr), viewName, expr)
}

// call returns the expression that calls a hidden function.
func call(pos syntax.Position, name string, args ...syntax.Expr) syntax.Expr {
	return &syntax.CallExpr{
		Fn:     &syntax.Ident{NamePos: pos, Name: name},
		Lparen: pos,
		Args:   args,
		Rparen: pos,
	}
}

// viewedAttribute reports whether a view answers for an attribute itself.
func viewedAttribute(name string) bool {
	if _, dropped := droppedStringMethods[name]; dropped || positioned[name] {
		return true
	}
	if _, found := combining[name]; found || name == "index" || name == "remove" {
		return true
	}
	for _, methods := range alignedMethods {
		if _, aligned := methods[name]; aligned {
			return true
		}
	}
	return false
}

// isText reports whether an expression is a string or a bytes literal.
func isText(expr syntax.Expr) bool {
	literal, ok := unwrapped(expr).(*syntax.Literal)
	return ok && (literal.Token == syntax.STRING ||
		literal.Token == syntax.BYTES)
}

// isLiteral reports whether an expression is a literal of any type.
func isLiteral(expr syntax.Expr) bool {
	_, ok := unwrapped(expr).(*syntax.Literal)
	return ok
}

// unwrapped returns an expression without the parentheses around it.
func unwrapped(expr syntax.Expr) syntax.Expr {
	for {
		paren, ok := expr.(*syntax.ParenExpr)
		if !ok {
			return expr
		}
		expr = paren.X
	}
}
