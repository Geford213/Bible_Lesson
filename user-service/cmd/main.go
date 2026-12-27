package main

import (
 "context"
 "errors"
 "fmt"
 "log/slog"
 "net/http"
 "os"
 "os/signal"
 "syscall"
 "time"
 _ "time/tzdata"

 auth "github.com/Quantum103/Tele_arch/user-service/internal/clients/auth"
 lessonsclient "github.com/Quantum103/Tele_arch/user-service/internal/clients/lessons"
 "github.com/Quantum103/Tele_arch/user-service/internal/config"
 "github.com/Quantum103/Tele_arch/user-service/internal/database"
 "github.com/Quantum103/Tele_arch/user-service/internal/httpapi"
 repo "github.com/Quantum103/Tele_arch/user-service/internal/repo"
 "github.com/Quantum103/Tele_arch/user-service/internal/service"
)

func main(){
 logger:=slog.New(slog.NewJSONHandler(os.Stdout,nil))
 cfg,err:=config.Load();if err!=nil{logger.Error("configuration error","error",err);os.Exit(1)}
 startupCtx,cancel:=context.WithTimeout(context.Background(),15*time.Second)
 pools,err:=database.Open(startupCtx,cfg.Database);cancel()
 if err!=nil{logger.Error("database startup failed","error",err);os.Exit(1)}
 defer pools.Close()

 studentsRepo:=repo.NewStudentRepositoryWithPools(pools.Runtime,pools.System)
 staffRepo,err:=repo.NewStaffManagementRepositoryWithReferralHMACKey(pools.System,cfg.ReferralHMACKey)
 if err!=nil{logger.Error("staff repository configuration failed","error",err);pools.Close();os.Exit(1)}
 referralBackfillCtx,referralBackfillCancel:=context.WithTimeout(context.Background(),15*time.Second)
 err=staffRepo.BackfillLegacyReferralCodes(referralBackfillCtx)
 referralBackfillCancel()
 if err!=nil{logger.Error("legacy staff referral code backfill failed","error",err);pools.Close();os.Exit(1)}
 conversationRepo:=repo.NewConversationRepositoryWithPools(pools.Runtime,pools.System)
 telegramRepo:=repo.NewStaffTelegramRepository(pools.System)
 eventRepo:=repo.NewStaffEventNotificationRepository(pools.System)
 conversationDeliveryRepo:=repo.NewConversationDeliveryRepository(pools.System)
 updateReceiptRepo:=repo.NewTelegramUpdateReceiptRepository(pools.Runtime)

 conversationService:=service.NewConversationService(conversationRepo)
 studentService:=service.NewStudentService(studentsRepo)
 authClient:=auth.New(cfg.AuthServiceURL,cfg.InternalServiceToken)
 lessonsClient:=lessonsclient.New(cfg.LessonsServiceURL,cfg.InternalServiceToken)
 staffManagementService:=service.NewStaffManagementServiceWithAuth(staffRepo,authClient)
 referralService:=service.NewStaffReferralService(staffRepo,conversationService)
 referralService.SetLessonReferralCatalog(lessonsClient)
 staffTelegramService:=service.NewStaffTelegramService(telegramRepo)

 handler, closeWebSockets:=httpapi.NewWithShutdown(httpapi.Dependencies{
  Auth:authClient,Lessons:lessonsClient,Students:studentService,Management:staffManagementService,
  Conversations:conversationService,Referrals:referralService,StaffTelegram:staffTelegramService,
  NotificationEvents:eventRepo,ConversationDeliveries:conversationDeliveryRepo,TelegramUpdateReceipts:updateReceiptRepo,
  ReadyCheck:func(ctx context.Context) error {
   if err:=pools.Runtime.Ping(ctx);err!=nil{return fmt.Errorf("runtime database: %w",err)}
   if err:=pools.System.Ping(ctx);err!=nil{return fmt.Errorf("system database: %w",err)}
   if err:=authClient.CheckReady(ctx);err!=nil{return fmt.Errorf("auth service: %w",err)}
   return nil
  },
  Audit:staffRepo,InternalServiceToken:cfg.InternalServiceToken,CookieSecure:cfg.CookieSecure,BotUsername:cfg.TelegramBotUsername,TrustedProxyCIDRs:cfg.TrustedProxyCIDRs,
 })
 server:=&http.Server{
  Addr:cfg.HTTPAddr,Handler:handler,ReadTimeout:cfg.ReadTimeout,ReadHeaderTimeout:cfg.ReadHeaderTimeout,
  // Long-lived WebSocket connections use operation-specific deadlines instead
  // of a global response timeout.
  IdleTimeout:cfg.IdleTimeout,
 }
 ctx,stop:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer stop()
 errCh:=make(chan error,1)
 go func(){logger.Info("User Service listening","address",cfg.HTTPAddr);errCh<-server.ListenAndServe()}()
 select{
 case <-ctx.Done():
  if err:=closeWebSockets();err!=nil{logger.Warn("close active WebSocket connections", "error", err)}
  shutdownCtx,cancel:=context.WithTimeout(context.Background(),15*time.Second)
  shutdownErr:=server.Shutdown(shutdownCtx)
  cancel()
  if shutdownErr!=nil{
   logger.Error("graceful shutdown failed; forcing HTTP server close","error",shutdownErr)
   _ = server.Close()
  }
  serveErr:=<-errCh
  if serveErr!=nil&&!errors.Is(serveErr,http.ErrServerClosed){
   logger.Error("HTTP server stopped","error",serveErr)
   pools.Close()
   os.Exit(1)
  }
  if shutdownErr!=nil{
   pools.Close()
   os.Exit(1)
  }
 case err:=<-errCh:
  if closeErr:=closeWebSockets();closeErr!=nil{logger.Warn("close active WebSocket connections", "error", closeErr)}
  if err!=nil&&!errors.Is(err,http.ErrServerClosed){
   logger.Error("HTTP server failed","error",err)
   pools.Close()
   os.Exit(1)
  }
 }
}
