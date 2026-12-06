package database

import "gorm.io/gorm"

// RestartToolResult contém apenas os campos destinados ao modelo. O conteúdo
// integral de auditoria (argumentos, metadados e diagnósticos) fica no ledger.
type RestartToolResult struct {
	ID     string
	Name   string
	Status string
	Output string
}

type ContinuationEvidence struct {
	Reason      string
	Results     []RestartToolResult
	Progress    string
	LoadedSkill bool
}

// O chamador fornece expressões SQL internas. A autorização pertence à
// consulta externa e todos os ancestrais pertencem ao turno selecionado.
func recoveryReasonInChainSQL(seed, turn string, presentation bool) string {
	priority := "(a.terminal_reason='restart') DESC"
	if presentation {
		// O limite oferece continuação mesmo sem texto ou recibos. A admissão
		// prioriza o reinício para preservar as restrições na execução.
		priority = "(a.terminal_reason='output_limit') DESC"
	}
	return "(" + executionChainFromSeedSQL(seed) + `SELECT a.terminal_reason FROM execution_chain c
 JOIN chat_turn_attempts a ON a.execution_id=c.execution_id
 WHERE a.turn_id=` + turn + ` AND a.state='interrupted' AND a.terminal_reason IN ('restart','output_limit') ORDER BY ` + priority + `, c.depth LIMIT 1)`
}

// A admissão já confirmou a posse da conversa e a base da continuação nesta
// transação. Um retry quebra a cadeia, inclusive quando repete o mesmo turno.
func readContinuationEvidence(tx *gorm.DB, userID, conversationID, turnID, baseExecution string) (*ContinuationEvidence, error) {
	chain := executionChainFromSeedSQL("SELECT ?,NULL,0")
	var evidence ContinuationEvidence
	if err := tx.Raw("SELECT COALESCE("+recoveryReasonInChainSQL("SELECT ?,NULL,0", "?", false)+", '')", baseExecution, turnID).Scan(&evidence.Reason).Error; err != nil || evidence.Reason == "" {
		return nil, err
	}

	// Quando há muitos resultados ou uma saída é extensa, o modelo ainda
	// pode consultar a base pelo get_messages. Nunca corte JSON ou texto exato.
	// A evidência também identifica a causa quando não há recibos locais.
	rows := make([]RestartToolResult, 0)
	err := tx.Raw(chain+`SELECT i.id, substr(coalesce(nullif(i.display_name,''),catalog.name,i.tool_catalog_id),1,128) AS name, i.status,
 CASE WHEN i.result_availability='available' AND json_valid(i.output)
 THEN CASE WHEN json_type(i.output)='object' THEN json_remove(i.output,'$.metadata') ELSE i.output END
 ELSE '' END AS output
 FROM execution_chain c JOIN tool_invocations i ON i.chat_execution_id=c.execution_id
 LEFT JOIN tool_catalog catalog ON catalog.id=i.tool_catalog_id
 WHERE i.origin_type='chat' AND i.user_id=? AND i.conversation_id=? AND i.turn_id=?
 ORDER BY c.depth, i.model_iteration DESC, i.queued_at DESC, i.id DESC LIMIT 9`,
		baseExecution, userID, conversationID, turnID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	evidence.Results = rows
	// A ativação pode estar fora da janela de recibos exibida ao modelo.
	if err := tx.Raw(chain+`SELECT EXISTS(SELECT 1 FROM execution_chain c
 JOIN tool_invocations i ON i.chat_execution_id=c.execution_id JOIN tool_catalog k ON k.id=i.tool_catalog_id
 WHERE i.origin_type='chat' AND i.user_id=? AND i.conversation_id=? AND i.turn_id=? AND k.name='load_skill')`, baseExecution, userID, conversationID, turnID).Scan(&evidence.LoadedSkill).Error; err != nil {
		return nil, err
	}
	if evidence.Reason == "output_limit" {
		err = tx.Raw(chain+`SELECT substr(m.content,1,2048) FROM execution_chain c
 JOIN chat_messages m ON m.chat_execution_id=c.execution_id
 JOIN chat_turn_attempts a ON a.execution_id=c.execution_id
 WHERE m.conversation_id=? AND m.turn_id=? AND m.role='assistant' AND m.id IS NOT a.response_message_id AND trim(m.content)<>''
 ORDER BY c.depth, m.created_at DESC, m.id DESC LIMIT 1`, baseExecution, conversationID, turnID).Scan(&evidence.Progress).Error
	}
	return &evidence, err
}
