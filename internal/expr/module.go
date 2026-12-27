package expr

import (
	"fmt"

	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
	"go.starlark.net/syntax"
)

// Module is an application module: functions and constants of the program
// that loads a template. See doc/expressions.md#application-modules.
//
// It is Starlark's module, but for what it says of a member
// that it does not have, which names the module.
type Module struct {
	*starlarkstruct.Module
}

var _ starlark.HasAttrs = (*Module)(nil)

// NewModule makes an application module, and freezes its members.
func NewModule(name string, members starlark.StringDict) *Module {
	members.Freeze()
	return &Module{&starlarkstruct.Module{Name: name, Members: members}}
}

// Attr returns a member of the module.
func (mod *Module) Attr(name string) (starlark.Value, error) {
	if value, ok := mod.Members[name]; ok {
		return value, nil
	}
	return nil, starlark.NoSuchAttrError(
		fmt.Sprintf("%s has no member '%s'", mod.Name, name))
}

// Runtime is the fixed part of the environment of one load's expressions.
//
// It is the names in Predeclared, and the application modules
// that the program gave the load. A nil Runtime has no modules.
type Runtime struct {
	names   starlark.StringDict
	bound   starlark.StringDict
	modules map[string]bool
}

// NewRuntime adds application modules to the names every expression has.
//
// The caller has checked that no module has the name of another,
// or a name that IsReserved reports.
func NewRuntime(modules []*Module) *Runtime {
	runtime := &Runtime{
		names:   make(starlark.StringDict, len(Predeclared)+len(modules)),
		modules: make(map[string]bool, len(modules)),
	}
	for name, value := range Predeclared {
		runtime.names[name] = value
	}
	for _, module := range modules {
		runtime.names[module.Name] = module
		runtime.modules[module.Name] = true
	}
	runtime.bound = withHidden(runtime.names)
	return runtime
}

// IsModule reports whether a name is an application module's.
func (runtime *Runtime) IsModule(name string) bool {
	return runtime != nil && runtime.modules[name]
}

// predeclared is the environment that an expression can name.
func (runtime *Runtime) predeclared() starlark.StringDict {
	if runtime == nil {
		return Predeclared
	}
	return runtime.names
}

// environment is what a compiled expression is bound to:
// the names it can spell, and those that the compiler adds.
func (runtime *Runtime) environment() starlark.StringDict {
	if runtime == nil {
		return bareEnvironment
	}
	return runtime.bound
}

// bareEnvironment is the environment with no application modules.
var bareEnvironment = withHidden(Predeclared)

// IsIdentifier reports whether an expression can spell a name.
//
// The parser decides, so that a keyword is not one. Python has one
// keyword more, `assert`, and s-reports takes no name that is a keyword.
func IsIdentifier(name string) bool {
	parsed, err := fileOptions.ParseExpr(exprFile, name, 0)
	if err != nil {
		return false
	}
	ident, ok := parsed.(*syntax.Ident)
	return ok && ident.Name == name && name != "assert"
}
