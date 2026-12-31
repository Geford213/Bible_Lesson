package main

import (
 "context"
 "fmt"
 "log/slog"
 "net/http"
 "os"
 "os/signal"
 "syscall"
 "time"
 _ "time/tzdata"

 "github.com/Quantum103/Tele_arch/lessons/internal/bibletext"
 "github.com/Quantum103/Tele_arch/lessons/internal/clients"
 "github.com/Quantum103/Tele_arch/lessons/internal/config"
 "github.com/Quantum103/Tele_arch/lessons/internal/database"
 "github.com/Quantum103/Tele_arch/lessons/internal/handlers"
 "github.com/Quantum103/Tele_arch/lessons/internal/middleware"
 repository "github.com/Quantum103/Tele_arch/lessons/internal/repo"
 "github.com/Quantum103/Tele_arch/lessons/internal/service"
 "github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

func main(){
 if err:=run();err!=nil{slog.Error("Lessons Service stopped","error",err);os.Exit(1)}
}
func run()error{
 logger:=slog.New(slog.NewJSONHandler(os.Stdout,nil))
 cfg,err:=config.Load();if err!=nil{return fmt.Errorf("load Lessons configuration: %w",err)}
 ctx,cancel:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer cancel()

 runtimePool,err:=database.OpenPool(ctx,cfg.DatabaseURL,20,"lessons_runtime",false);if err!=nil{return fmt.Errorf("connect runtime PostgreSQL: %w",err)};defer runtimePool.Close()
 if err:=database.VerifyLessonsSchema(ctx,runtimePool);err!=nil{return fmt.Errorf("verify Lessons PostgreSQL schema: %w",err)}
 dbExecutor,err:=repository.NewSignedDatabaseExecutor(runtimePool,cfg.RLSContextKey,cfg.RLSContextKeyID)
 if err!=nil{return fmt.Errorf("configure signed Lessons database executor: %w",err)}
 // Probe through the real signed executor so startup cannot pass with a
 // missing verifier, inactive Platform key, or broken Lessons RLS policy.
 var defaultCategoryCount int64
 if err:=dbExecutor.QueryRow(ctx,`SELECT count(*) FROM course_categories WHERE is_default`).Scan(&defaultCategoryCount);err!=nil{
  return fmt.Errorf("verify signed Lessons RLS access: %w",err)
 }
 if defaultCategoryCount!=1{
  return fmt.Errorf("verify Lessons default category: expected exactly one, got %d",defaultCategoryCount)
 }

 httpClient:=&http.Client{Timeout:5*time.Second}
 authClient,userClient,err:=clients.New(clients.Config{
  AuthBaseURL:cfg.AuthServiceURL,UserBaseURL:cfg.UserServiceURL,
  AuthServiceToken:cfg.AuthServiceToken,UserServiceToken:cfg.UserServiceToken,HTTPClient:httpClient,
 })
 if err!=nil{return fmt.Errorf("configure Auth/User Service clients: %w",err)}
 notificationClient,err:=clients.NewNotificationClient(cfg.NotificationsServiceURL,cfg.UserServiceToken,httpClient)
 if err!=nil{return fmt.Errorf("configure Notifications Service client: %w",err)}

 catalogRepo:=repository.NewCatalogRepositoryWithExecutor(dbExecutor)
 contentRepo:=repository.NewContentRepositoryWithExecutor(dbExecutor)
 enrollmentRepo:=repository.NewEnrollmentRepositoryWithExecutor(dbExecutor)
 enrollmentRepo.SetCompletionNotifier(notificationClient)
 courseEnrollmentRepo:=repository.NewCourseEnrollmentRepositoryWithExecutor(dbExecutor,userClient)
 answerRepo:=repository.NewAnswerRepositoryWithExecutor(dbExecutor)
 curatorRepo:=repository.NewCuratorLearningRepositoryWithExecutor(dbExecutor,userClient)
 bibleRepo:=repository.NewBibleChapterRepositoryWithExecutor(dbExecutor)
 dashboardRepo:=repository.NewDashboardStatisticsRepositoryWithExecutor(dbExecutor)

 catalogService:=service.NewCatalogService(catalogRepo,contentRepo)
 authoringService:=service.NewAuthoringService(catalogRepo)
 learningService:=service.NewLearningService(userClient,catalogRepo,contentRepo,enrollmentRepo,answerRepo,courseEnrollmentRepo)
 curatorLearningService:=service.NewCuratorLearningService(curatorRepo)
 dashboardService:=service.NewDashboardStatisticsService(userClient,dashboardRepo)
 cabinetService:=service.NewStudentCabinetService(userClient,courseEnrollmentRepo)
 externalBibleClient:=&http.Client{Timeout:12*time.Second}
 bibleService:=service.NewBibleChapterService(
  bibleRepo,bibletext.NewMidvashClient(externalBibleClient),
  bibletext.NewGetBibleClient(externalBibleClient),logger,
 )

 handler,err:=handlers.NewHandler(handlers.Dependencies{
  Auth:authClient,Users:userClient,Catalog:catalogService,Authoring:authoringService,
  CourseLearning:curatorLearningService,Dashboard:dashboardService,
  Cabinet:cabinetService,Learning:learningService,Bible:bibleService,
  PublicOrigin:cfg.PublicOrigin,InternalServiceTokens:cfg.InternalServiceTokens,
  Logger:logger,Database:runtimePool,Notifications:notificationClient,
 })
 if err!=nil{return fmt.Errorf("build Lessons HTTP API: %w",err)}
 logger.Info("Lessons Service listening","address",cfg.HTTPAddr)
 if err:=servicehttp.Run(ctx,cfg.HTTPAddr,middleware.SecurityHeaders(handler));err!=nil{return err}
 return nil
}
