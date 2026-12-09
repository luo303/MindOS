package main

import (
	"context"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/approval"
	"github.com/luo303/mindos/backend/internal/chat"
	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/config"
	"github.com/luo303/mindos/backend/internal/knowledge"
	"github.com/luo303/mindos/backend/internal/mcp"
	"github.com/luo303/mindos/backend/internal/memory"
	platformmcp "github.com/luo303/mindos/backend/internal/platform/mcp"
	"github.com/luo303/mindos/backend/internal/todo"
)

type chatServices struct {
	chat           *chat.Service
	models         *chatmodel.Service
	mcp            *mcp.Service
	todos          *todo.Service
	memories       *memory.Service
	messageIndexer *chat.MessageIndexer
}

func newChatServices(
	cfg *config.Config, db *gorm.DB, modelCipher *chatmodel.Cipher, indexes searchIndexes, sqlExecutor *agent.SQLExecutor,
	embedding knowledge.Embedder, log *zap.Logger,
) chatServices {
	// prober 用 agent.Probe：连通性测试必须走问答用的同一个客户端，
	// "探针能过、真实调用失败"是最没用的测试结果。
	chatModelSvc := chatmodel.NewService(chatmodel.NewRepository(db), modelCipher, agent.Probe)
	mcpSvc := mcp.NewService(db, modelCipher, &platformmcp.Client{}, cfg.MCP.Enabled)
	log.Info("chat model config ready", zap.String("data_dir", cfg.App.DataDir))

	// —— 检索与问答 ——
	//
	// Searcher 只给 agent 的 search_knowledge 工具用：宿主不再预检索，
	// 是否检索、检索几次由模型在 ReAct 循环里决定。
	// embedding 为 nil 时 Search 直接报"未配置"，不会悄悄退化成全文检索。
	// SEARCH_BACKEND=es 时换成 ES 读模型；否则保持 PG 原生检索。
	knowledgeRepo := knowledge.NewRepository(db)
	var searcher knowledge.SearcherAPI = knowledge.NewSearcher(knowledgeRepo, embedding)
	if indexes.client != nil {
		searcher = knowledge.NewESSearcher(indexes.client, embedding, cfg.Elastic.IndexPrefix)
	}

	todoSvc := todo.NewService(todo.NewRepository(db))
	approvalSvc := approval.NewService(approval.NewRepository(db))

	limits := agent.DefaultLimits()
	limits.MaxIterations = cfg.Agent.MaxSteps
	limits.ContextWindow = cfg.Agent.ContextWindow
	limits.OutputReserve = cfg.Agent.OutputReserve
	limits.ContextMargin = cfg.Agent.ContextMargin
	agentBuilder := agent.NewBuilder(
		knowledgeRetriever{searcher: searcher},
		sqlExecutor,
		todoSvc,
		limits,
		cfg.Rag.TopK,
	).WithChunkVisibility(knowledgeRepo.VisibleChunkIDs)

	// 会话冷层：消息索引器负责写 ES，MessageSearcher 负责召回。
	// embedding 为 nil 时只走关键词，摘要仍可用。
	var messageIndexer *chat.MessageIndexer
	var chatMemory *chat.ConversationMemory
	if indexes.client != nil {
		conversationRepo := chat.NewConversationRepository(db)
		messageSearcher := chat.NewMessageSearcher(indexes.client, embedding, cfg.Elastic.IndexPrefix)
		chatMemory = chat.NewConversationMemory(conversationRepo, messageSearcher, log.Named("memory"))
		messageIndexer = chat.NewMessageIndexer(db, indexes.client, cfg.Elastic.IndexPrefix, embedding, log.Named("search"))
	}

	memoryRepo := memory.NewRepository(db)
	if indexes.memories != nil {
		memoryRepo.WithIndexSync()
	}
	preferences := memory.NewService(memoryRepo).WithEmbeddings(embedding, cfg.Embedding.APIBase, cfg.Embedding.Model)
	if cfg.Elastic.MemoryRecall {
		preferences.WithESRecall(indexes.memories, log.Named("memory-search"))
	}
	agentBuilder.WithMemorySearch(preferences)
	chatSvc := chat.NewService(
		chatModelSvc,
		chat.NewRepository(db),
		agentBuilder,
		chat.NewConversationRepository(db),
		chatMemory,
		approvalSvc,
		log.Named("chat"),
	).WithPreferences(preferences)
	withMCPAgent(agentBuilder, chatSvc, mcpSvc)

	return chatServices{
		chat:           chatSvc,
		models:         chatModelSvc,
		mcp:            mcpSvc,
		todos:          todoSvc,
		memories:       preferences,
		messageIndexer: messageIndexer,
	}
}

// knowledgeRetriever 把 knowledge.Searcher 适配成 agent.Retriever。
//
// 适配放在启动装配层：agent 不该为了一个方法认识 knowledge 的类型，
// knowledge 也不该知道有人要拿它喂模型。这层转换只有一行循环，
// 却让 agent 包可以脱离数据库测试。
type knowledgeRetriever struct{ searcher knowledge.SearcherAPI }

func (r knowledgeRetriever) Search(ctx context.Context, ownerID int64, query string, limit int) ([]agent.Hit, error) {
	result, err := r.searcher.Search(ctx, ownerID, query, limit, knowledge.DocumentFilter{})
	if err != nil {
		return nil, err
	}
	hits := make([]agent.Hit, 0, len(result.Hits))
	for _, hit := range result.Hits {
		hits = append(hits, agent.Hit{
			DocumentID:  hit.DocumentID,
			ChunkID:     hit.ChunkID,
			Seq:         hit.Seq,
			Title:       hit.Title,
			Heading:     hit.Heading,
			Content:     hit.Content,
			StartOffset: hit.StartOffset,
			EndOffset:   hit.EndOffset,
			Similarity:  hit.Similarity,
			RRFScore:    hit.RRFScore,
		})
	}
	return hits, nil
}
