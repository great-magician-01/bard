package ai

func obj(props map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{
		"type":                 "object",
		"properties":           props,
		"required":             required,
		"additionalProperties": false,
	}
}

func str() map[string]any     { return map[string]any{"type": "string"} }
func num() map[string]any     { return map[string]any{"type": "number"} }
func boolean() map[string]any { return map[string]any{"type": "boolean"} }
func enum(values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values}
}
func arr(items map[string]any) map[string]any {
	return map[string]any{"type": "array", "items": items}
}
func anyObj() map[string]any { return map[string]any{"type": "object"} }

// SchemaFor returns the structured output contract used for a named AI task.
func SchemaFor(name string) *ToolSchema {
	switch name {
	case "extract":
		entity := obj(map[string]any{
			"temp_id": str(), "kind": str(), "name": str(), "aliases": arr(str()), "summary": str(),
			"attributes": anyObj(), "confidence": num(), "block_id": str(), "quote": str(),
		}, "temp_id", "kind", "name", "aliases", "summary", "attributes", "confidence", "block_id", "quote")
		mention := obj(map[string]any{
			"temp_id": str(), "block_id": str(), "quote": str(), "resolution": str(), "confidence": num(),
		}, "temp_id", "block_id", "quote", "resolution", "confidence")
		fact := obj(map[string]any{
			"temp_id": str(), "type": str(), "content": str(), "block_id": str(), "quote": str(), "confidence": num(),
		}, "temp_id", "type", "content", "block_id", "quote", "confidence")
		relation := obj(map[string]any{
			"from": str(), "to": str(), "kind": str(), "description": str(), "block_id": str(), "quote": str(),
		}, "from", "to", "kind", "description", "block_id", "quote")
		setup := obj(map[string]any{
			"title": str(), "description": str(), "expected_payoff": str(), "block_id": str(), "quote": str(),
		}, "title", "description", "expected_payoff", "block_id", "quote")
		payoff := obj(map[string]any{
			"foreshadow_id": str(), "block_id": str(), "quote": str(), "confidence": num(),
		}, "foreshadow_id", "block_id", "quote", "confidence")
		return &ToolSchema{Name: "extract", Description: "返回从正文中抽取的实体、提及、事实、关系与伏笔线索", Schema: obj(map[string]any{
			"entities": arr(entity), "mentions": arr(mention), "facts": arr(fact), "relations": arr(relation),
			"foreshadowing": obj(map[string]any{"setups": arr(setup), "payoffs": arr(payoff)}, "setups", "payoffs"),
		}, "entities", "mentions", "facts", "relations", "foreshadowing")}
	case "normalize":
		decision := obj(map[string]any{"temp_id": str(), "match_entity_id": map[string]any{"type": []string{"string", "null"}}}, "temp_id", "match_entity_id")
		return &ToolSchema{Name: "normalize", Description: "返回候选新实体是否与已有实体为同一实体的归一判断", Schema: obj(map[string]any{"decisions": arr(decision)}, "decisions")}
	case "summary":
		return &ToolSchema{Name: "summary", Description: "返回章节或场景的核心事件、人物变化与关键线索摘要", Schema: obj(map[string]any{"summary": str()}, "summary")}
	case "rollup_summary":
		return &ToolSchema{Name: "rollup_summary", Description: "返回一组章节摘要的总览摘要", Schema: obj(map[string]any{"summary": str()}, "summary")}
	case "findings":
		evidence := obj(map[string]any{"type": str(), "id": str(), "note": str()}, "type", "note")
		finding := obj(map[string]any{
			"category": str(), "severity": enum("info", "warn", "error"), "block_id": str(), "quote": str(),
			"title": str(), "message": str(), "suggestion": str(), "evidence": arr(evidence),
		}, "category", "severity", "block_id", "quote", "title", "message", "suggestion", "evidence")
		return &ToolSchema{Name: "findings", Description: "返回审稿发现的问题列表", Schema: obj(map[string]any{"findings": arr(finding)}, "findings")}
	case "art_prompts":
		params := obj(map[string]any{"aspect_ratio": str(), "composition": str(), "lighting": str()}, "aspect_ratio", "composition", "lighting")
		p := obj(map[string]any{
			"entity_id": str(), "title": str(), "prompt_zh": str(), "prompt_en": str(),
			"negative_prompt": str(), "params": params,
		}, "entity_id", "title", "prompt_zh", "prompt_en", "negative_prompt", "params")
		return &ToolSchema{Name: "art_prompts", Description: "返回每个实体的结构化美术提示词", Schema: obj(map[string]any{"prompts": arr(p)}, "prompts")}
	}
	return nil
}

// ToolFor returns the function tool definition for a named structured task.
func ToolFor(name string) *Tool {
	s := SchemaFor(name)
	if s == nil {
		return nil
	}
	return &Tool{
		Type: "function",
		Function: ToolFunction{
			Name:        s.Name,
			Description: s.Description,
			Parameters:  s.Schema,
		},
	}
}
