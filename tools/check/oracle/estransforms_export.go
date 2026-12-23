// Goes into tsc/internal/transformers/estransforms, so that transformed.go can run each transform by
// itself.
package estransforms

var (
	OnlyUsing             = newUsingDeclarationTransformer
	OnlyDecorators        = newESDecoratorTransformer
	OnlyClassFields       = newClassFieldsTransformer
	OnlyLogicalAssignment = newLogicalAssignmentTransformer
	OnlyNullish           = newNullishCoalescingTransformer
	OnlyOptionalChain     = newOptionalChainTransformer
	OnlyOptionalCatch     = newOptionalCatchTransformer
	OnlyRestSpread        = newObjectRestSpreadTransformer
	OnlyForAwait          = newforawaitTransformer
	OnlyTaggedTemplate    = newTaggedTemplateLiftRestrictionTransformer
	OnlyAsync             = newAsyncTransformer
	OnlyPower             = newExponentiationTransformer
)
