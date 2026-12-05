---
title: "Context Providers"
weight: 13
---

# Context Providers e Prompt Cache

Providers de contexto injetam `memory`, `workspace`, `tasklist` e outros no prompt sob orçamento. O Prompt Cache reaproveita prefixos estáveis para reduzir custo e latência; a sumarização compacta histórico longo quando o contexto aperta.

## Regras de contexto

Em **Configurações → Regras de contexto**, escolha **Nova regra** e informe um nome, o alcance, os padrões de arquivo (um por linha) e as instruções. Uma regra pessoal pode acompanhar a conta entre projetos. Uma regra do projeto vale na pasta selecionada. Por exemplo, `frontend/**/*.tsx` alcança componentes tanto diretamente em `frontend` quanto nas subpastas.

O Assistente reconhece automaticamente regras por arquivo em `.cursor/rules/**/*.mdc` do projeto aberto. As instruções entram no contexto quando você referencia um arquivo correspondente ou quando o agente o lê durante o turno. O arquivo pode estar fechado no editor. Um anexo comum informa só o nome. Para ele, uma regra como `**/*.ts` pode valer, enquanto `src/**/*.ts` exige um caminho identificado no projeto. As permissões de leitura e escrita continuam nas ferramentas.

A grade reúne as regras locais e de plugins, mostra seus padrões e informa se estão ativas. Abra a linha para ler os detalhes. Use a toolbar ou o menu de contexto para mudar o estado. Regras que vieram de plugins passam a valer depois de ativadas e uma nova revisão exige nova ativação. No perfil, a seção de provedores de contexto permite desligar o provedor. A paleta oferece **Abrir regras de contexto**.
