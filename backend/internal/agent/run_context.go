package agent

// RunMeta 由宿主绑定运行身份与工具权限，不接受模型指定。
type RunMeta struct {
	OwnerID        int64
	CheckpointID   string
	ConversationID int64
	UserMessageID  int64
	ChatModelID    int64
	MemoryEnabled  bool
	ExternalTools  []ExternalTool
}
