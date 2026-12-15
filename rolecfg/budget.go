package rolecfg

// BudgetBlock is context-economy §10's "Budget rules" block, the same text in
// every role template that runs commands and in every drafted role's prompt,
// whitespace folded to single spaces (a template wraps it over lines).
const BudgetBlock = "**Budget.** What you read stays in your context and is read again at every step. " +
	"Read a file by the lines you need, a symbol through the code index when there is one. " +
	"Never paste a list, a log or a diff into a message: put it in a report or a file and name it. " +
	"A revision says what changed, and names the earlier message by its id. " +
	"Read a long body with `agentbus show <id>` only when your task needs it."
