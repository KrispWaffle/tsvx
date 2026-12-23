// Copied into internal/checker of TypeScript's own compiler, so that types.go can compare types.
package checker

import (
	"github.com/microsoft/TypeScript/tsc/internal/ast"
)

// Relations says with 1 or 0 for each relation whether the types have it, and gives the errors that
// "assignable" has.
func (c *Checker) Relations(source *Type, target *Type, node *ast.Node) (string, []*ast.Diagnostic) {
	answers := ""
	for _, relation := range []*Relation{c.identityRelation, c.strictSubtypeRelation, c.subtypeRelation, c.comparableRelation} {
		if c.isTypeRelatedTo(source, target, relation) {
			answers += "1"
		} else {
			answers += "0"
		}
	}
	var errors []*ast.Diagnostic
	if c.checkTypeRelatedToEx(source, target, c.assignableRelation, node, nil, &errors) {
		answers += "1"
	} else {
		answers += "0"
	}
	return answers, errors
}

// TypeOfExpression is the type of an expression, as an editor shows it.
func (c *Checker) TypeOfExpression(node *ast.Node) *Type {
	return c.getRegularTypeOfLiteralType(c.getTypeOfExpression(node))
}
