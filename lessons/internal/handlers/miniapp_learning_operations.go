package handlers

import (
 "errors"
 "net/http"
 "strings"

 "github.com/Quantum103/Tele_arch/lessons/internal/domain"
 "github.com/Quantum103/Tele_arch/lessons/internal/service"
)

func (h *miniAppHandler) startCourse(w http.ResponseWriter,r *http.Request) {
 student,ok:=h.getStudent(w,r);if !ok{return}
 courseID,ok:=miniAppPathID(w,r,"courseID");if !ok{return}
 var input miniAppStartCourseRequest
 if !decodeMiniAppJSON(w,r,&input){return}
 if input.Mode!="ai"&&input.Mode!="curator" {writeJSON(w,http.StatusBadRequest,apiErrorResponse{Error:"invalid_learning_mode"});return}
 progress,err:=h.deps.Learning.StartCourse(r.Context(),student.ID,courseID,input.Mode)
 if err!=nil {writeMiniAppDomainError(w,err);return}
 writeJSON(w,http.StatusOK,progress)
}

func (h *miniAppHandler) courseRunLessons(w http.ResponseWriter,r *http.Request) {
 student,ok:=h.getStudent(w,r);if !ok{return}
 runID,ok:=miniAppPathID(w,r,"runID");if !ok{return}
 lessons,err:=h.deps.Learning.CourseLessons(r.Context(),student.ID,runID)
 if err!=nil {writeMiniAppDomainError(w,err);return}
 if lessons==nil {lessons=[]domain.CourseEnrollmentLesson{}}
 writeJSON(w,http.StatusOK,map[string]any{"lessons":lessons})
}

func (h *miniAppHandler) startLesson(w http.ResponseWriter,r *http.Request) {
 student,ok:=h.getStudent(w,r);if !ok{return}
 runID,ok:=miniAppPathID(w,r,"runID");if !ok{return}
 lessonID,ok:=miniAppPathID(w,r,"lessonID");if !ok{return}
 active,err:=h.deps.Learning.ActiveCourse(r.Context(),student.ID)
 if err!=nil {writeMiniAppDomainError(w,err);return}
 if active.Enrollment.ID!=runID||active.Enrollment.Status!="in_progress" {writeMiniAppDomainError(w,domain.ErrInvalidState);return}
 progress,err:=h.deps.Learning.StartLessonForCourse(r.Context(),student.ID,runID,active.Enrollment.CourseID,lessonID)
 if err!=nil {writeMiniAppDomainError(w,err);return}
 state,err:=h.deps.Learning.ListLessonQuestions(r.Context(),student.ID,progress.Enrollment.ID)
 if err!=nil {writeMiniAppDomainError(w,err);return}
 response:=miniAppLessonQuestionsResponse{Progress:state.Progress,LessonDescription:state.LessonDescription,Questions:make([]miniAppQuestion,0,len(state.Questions)),AtEnd:len(state.Questions)==0}
 for _,question:=range state.Questions {response.Questions=append(response.Questions,miniAppQuestionFromState(question))}
 writeJSON(w,http.StatusOK,response)
}

func (h *miniAppHandler) openQuestion(w http.ResponseWriter,r *http.Request) {
 student,ok:=h.getStudent(w,r);if !ok{return}
 enrollmentID,ok:=miniAppPathID(w,r,"enrollmentID");if !ok{return}
 questionID,ok:=miniAppPathID(w,r,"questionID");if !ok{return}
 state,err:=h.deps.Learning.OpenQuestion(r.Context(),student.ID,enrollmentID,questionID)
 if err!=nil {writeMiniAppDomainError(w,err);return}
 writeJSON(w,http.StatusOK,miniAppStateResponse(state,false))
}

func (h *miniAppHandler) submitAnswer(w http.ResponseWriter,r *http.Request) {
 student,ok:=h.getStudent(w,r);if !ok{return}
 enrollmentID,ok:=miniAppPathID(w,r,"enrollmentID");if !ok{return}
 questionID,ok:=miniAppPathID(w,r,"questionID");if !ok{return}
 var input miniAppAnswerRequest
 if !decodeMiniAppJSON(w,r,&input){return}
 if strings.TrimSpace(input.IdempotencyKey)==""||len(input.IdempotencyKey)>128||len(input.AnswerText)>10000 {writeJSON(w,http.StatusBadRequest,apiErrorResponse{Error:"invalid_answer"});return}
 _,err:=h.deps.Learning.SubmitAnswer(r.Context(),domain.AnswerSubmission{StudentID:student.ID,EnrollmentID:enrollmentID,QuestionID:questionID,AnswerText:input.AnswerText,SelectedOptionIDs:input.SelectedOptionIDs,IdempotencyKey:input.IdempotencyKey})
 if err!=nil {writeMiniAppDomainError(w,err);return}
 state,err:=h.deps.Learning.OpenQuestion(r.Context(),student.ID,enrollmentID,questionID)
 if err!=nil {writeMiniAppDomainError(w,err);return}
 writeJSON(w,http.StatusOK,miniAppStateResponse(state,false))
}

func (h *miniAppHandler) navigateQuestion(w http.ResponseWriter,r *http.Request) {
 student,ok:=h.getStudent(w,r);if !ok{return}
 enrollmentID,ok:=miniAppPathID(w,r,"enrollmentID");if !ok{return}
 var input miniAppNavigateRequest
 if !decodeMiniAppJSON(w,r,&input){return}
 var state service.NavigationState
 var err error
 switch input.Direction {
 case "next": state,err=h.deps.Learning.NextQuestion(r.Context(),student.ID,enrollmentID)
 case "previous": state,err=h.deps.Learning.PreviousQuestion(r.Context(),student.ID,enrollmentID)
 default: writeJSON(w,http.StatusBadRequest,apiErrorResponse{Error:"invalid_direction"});return
 }
 if errors.Is(err,domain.ErrNoNextQuestion) {
  progress,e:=h.deps.Learning.GetProgress(r.Context(),student.ID,enrollmentID)
  if e!=nil {writeMiniAppDomainError(w,e);return}
  writeJSON(w,http.StatusOK,miniAppQuestionResponse{Progress:progress,AtEnd:true});return
 }
 if errors.Is(err,domain.ErrNoPreviousQuestion) {
  progress,e:=h.deps.Learning.GetProgress(r.Context(),student.ID,enrollmentID)
  if e!=nil||progress.Enrollment.CurrentQuestionID==nil {writeMiniAppDomainError(w,domain.ErrInvalidState);return}
  state,err=h.deps.Learning.OpenQuestion(r.Context(),student.ID,enrollmentID,*progress.Enrollment.CurrentQuestionID)
 }
 if err!=nil {writeMiniAppDomainError(w,err);return}
 writeJSON(w,http.StatusOK,miniAppStateResponse(state,false))
}

func (h *miniAppHandler) completeLesson(w http.ResponseWriter,r *http.Request) {
 student,ok:=h.getStudent(w,r);if !ok{return}
 enrollmentID,ok:=miniAppPathID(w,r,"enrollmentID");if !ok{return}
 if r.Body!=nil {_=r.Body.Close()}
 enrollment,err:=h.deps.Learning.CompleteLesson(r.Context(),student.ID,enrollmentID)
 if err!=nil {writeMiniAppDomainError(w,err);return}
 writeJSON(w,http.StatusOK,miniAppCompleteResponse{Enrollment:enrollment})
}
