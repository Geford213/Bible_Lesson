package service

func newConversationEventHub() *conversationEventHub {
	return &conversationEventHub{subscribers: make(map[uint64]chan struct{})}
}

func (h *conversationEventHub) subscribe() (<-chan struct{}

// publish использует буфер на один элемент: несколько быстрых сообщений сворачиваются
// в один сигнал перечитать историю, поэтому медленный клиент не блокирует отправителя.
func (h *conversationEventHub) publish() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, events := range h.subscribers {
		select {
		case events <- struct{}{}:
		default:
		}
	}
}

func (s *ConversationService) PublishConversationChanged() {
	if s == nil || s.events == nil {
		return
	}
	s.events.publish()
}

func (s *ConversationService) SubscribeConversationEvents() (<-chan struct{}
