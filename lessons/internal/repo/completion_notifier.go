package repository
import "context"
type LessonCompletionNotifier interface { NotifyLessonCompleted(context.Context,int64,int64)error }
