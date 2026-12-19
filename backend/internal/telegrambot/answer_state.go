package telegrambot

import (
	"context"
	"strconv"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

type answerStateKey struct {
	studentID    int64
	enrollmentID int64
	questionID   int64
}

type answerLearningService interface {
	CurrentQuestion(context.Context, int64) (service.NavigationState, error)
	SubmitAnswer(context.Context, domain.AnswerSubmission) (service.SubmissionResult, error)
}

type telegramMessageDeleter interface {
	DeleteMessage(context.Context, int64, int64) error
}

func (b *Bot) rememberMainMessage(chatID, messageID int64) {
	if chatID <= 0 || messageID <= 0 {
		return
	}
	b.messageMu.Lock()
	b.mainMessages[chatID] = messageID
	b.messageMu.Unlock()
}

func (b *Bot) knownMainMessage(chatID int64) int64 {
	b.messageMu.RLock()
	defer b.messageMu.RUnlock()
	return b.mainMessages[chatID]
}

func (b *Bot) isChoiceEditing(key answerStateKey) bool {
	b.choiceMu.Lock()
	defer b.choiceMu.Unlock()
	return b.choiceEditing[key]
}

func (b *Bot) setChoiceEditing(key answerStateKey, editing bool) {
	b.choiceMu.Lock()
	defer b.choiceMu.Unlock()
	if editing {
		b.choiceEditing[key] = true
		return
	}
	delete(b.choiceEditing, key)
}

func (b *Bot) clearChoiceState(key answerStateKey) {
	b.choiceMu.Lock()
	delete(b.choiceEditing, key)
	delete(b.multiDrafts, key)
	b.choiceMu.Unlock()
}

func (b *Bot) seedMultiDraft(key answerStateKey, optionIDs []int64) {
	b.choiceMu.Lock()
	defer b.choiceMu.Unlock()
	selected := make(map[int64]struct{}, len(optionIDs))
	for _, id := range optionIDs {
		selected[id] = struct{}{}
	}
	b.multiDrafts[key] = selected
}

func (b *Bot) toggleMultiDraft(key answerStateKey, optionID int64) {
	b.choiceMu.Lock()
	defer b.choiceMu.Unlock()
	selected, exists := b.multiDrafts[key]
	if !exists {
		selected = make(map[int64]struct{})
		b.multiDrafts[key] = selected
	}
	if _, checked := selected[optionID]; checked {
		delete(selected, optionID)
	} else {
		selected[optionID] = struct{}{}
	}
}

// setMultiDraftOption applies the desired state, so redelivery of one callback
// cannot invert the selection a second time.
func (b *Bot) setMultiDraftOption(key answerStateKey, optionID int64, checked bool) {
	b.choiceMu.Lock()
	defer b.choiceMu.Unlock()
	selected, exists := b.multiDrafts[key]
	if !exists {
		selected = make(map[int64]struct{})
		b.multiDrafts[key] = selected
	}
	if checked {
		selected[optionID] = struct{}{}
		return
	}
	delete(selected, optionID)
}

// seedMultiDraftFromMarkup restores a volatile draft after a process restart.
// Callback data stores the action's target state; for older keyboards, the
// selected marker in the button label is used as a compatibility fallback.
func (b *Bot) seedMultiDraftFromMarkup(key answerStateKey, markup *InlineKeyboardMarkup) {
	b.choiceMu.Lock()
	defer b.choiceMu.Unlock()
	if _, exists := b.multiDrafts[key]; exists {
		return
	}
	selected := make(map[int64]struct{})
	if markup != nil {
		for _, row := range markup.InlineKeyboard {
			for _, item := range row {
				parts := strings.Split(item.CallbackData, ":")
				if len(parts) < 4 || parts[0] != "t" {
					continue
				}
				enrollmentID, errEnrollment := strconv.ParseInt(parts[1], 10, 64)
				questionID, errQuestion := strconv.ParseInt(parts[2], 10, 64)
				optionID, errOption := strconv.ParseInt(parts[3], 10, 64)
				if errEnrollment != nil || errQuestion != nil || errOption != nil ||
					enrollmentID != key.enrollmentID || questionID != key.questionID || optionID <= 0 {
					continue
				}
				if len(parts) == 5 {
					switch parts[4] {
					case "0":
						selected[optionID] = struct{}{}
					case "1":
						delete(selected, optionID)
					}
				} else if strings.HasPrefix(item.Text, "✅ ") {
					selected[optionID] = struct{}{}
				}
			}
		}
	}
	b.multiDrafts[key] = selected
}

func hasMultiDraftControls(markup *InlineKeyboardMarkup, key answerStateKey) bool {
	if markup == nil {
		return false
	}
	for _, row := range markup.InlineKeyboard {
		for _, item := range row {
			parts := strings.Split(item.CallbackData, ":")
			if len(parts) < 4 || parts[0] != "t" {
				continue
			}
			enrollmentID, errEnrollment := strconv.ParseInt(parts[1], 10, 64)
			questionID, errQuestion := strconv.ParseInt(parts[2], 10, 64)
			if errEnrollment == nil && errQuestion == nil &&
				enrollmentID == key.enrollmentID && questionID == key.questionID {
				return true
			}
		}
	}
	return false
}

func multiDraftOptionSelectedInMarkup(markup *InlineKeyboardMarkup, key answerStateKey, optionID int64) bool {
	if markup == nil {
		return false
	}
	for _, row := range markup.InlineKeyboard {
		for _, item := range row {
			parts := strings.Split(item.CallbackData, ":")
			if len(parts) < 4 || parts[0] != "t" {
				continue
			}
			enrollmentID, errEnrollment := strconv.ParseInt(parts[1], 10, 64)
			questionID, errQuestion := strconv.ParseInt(parts[2], 10, 64)
			buttonOptionID, errOption := strconv.ParseInt(parts[3], 10, 64)
			if errEnrollment != nil || errQuestion != nil || errOption != nil ||
				enrollmentID != key.enrollmentID || questionID != key.questionID || buttonOptionID != optionID {
				continue
			}
			if len(parts) == 5 {
				return parts[4] == "0"
			}
			return strings.HasPrefix(item.Text, "✅ ")
		}
	}
	return false
}

func (b *Bot) multiDraftSelection(key answerStateKey) []int64 {
	b.choiceMu.Lock()
	defer b.choiceMu.Unlock()
	selected := b.multiDrafts[key]
	result := make([]int64, 0, len(selected))
	for id := range selected {
		result = append(result, id)
	}
	return result
}
