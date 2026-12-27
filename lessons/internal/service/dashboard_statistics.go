package service

import (
 "context"
 "strings"
 "time"
 "github.com/Quantum103/Tele_arch/lessons/internal/clients"
 "github.com/Quantum103/Tele_arch/lessons/internal/domain"
)

type DashboardIdentityProvider interface {
 GetDashboardIdentityStatistics(context.Context,int64,string,int)(clients.DashboardIdentitySnapshot,error)
}
type DashboardLearningStore interface {
 AddLearningAnalytics(context.Context,[]int64,string,*domain.DashboardStatistics)error
}
type DashboardStatisticsService struct { identity DashboardIdentityProvider; learning DashboardLearningStore }
func NewDashboardStatisticsService(identity DashboardIdentityProvider,learning DashboardLearningStore)*DashboardStatisticsService{
 return &DashboardStatisticsService{identity:identity,learning:learning}
}
func(s *DashboardStatisticsService)GetDashboardStatistics(ctx context.Context,staffID int64,timezone string)(domain.DashboardStatistics,error){
 return s.GetDashboardStatisticsForPeriod(ctx,staffID,timezone,domain.DefaultDashboardCuratorPerformancePeriodDays)
}
func(s *DashboardStatisticsService)GetDashboardStatisticsForPeriod(ctx context.Context,staffID int64,timezone string,periodDays int)(domain.DashboardStatistics,error){
 if staffID<=0{return domain.DashboardStatistics{},domain.ErrInvalidInput}
 timezone=strings.TrimSpace(timezone);if timezone==""{timezone="UTC"}
 if _,err:=time.LoadLocation(timezone);err!=nil{return domain.DashboardStatistics{},domain.ErrInvalidInput}
 if !domain.IsValidDashboardCuratorPerformancePeriodDays(periodDays){return domain.DashboardStatistics{},domain.ErrInvalidInput}
 snapshot,err:=s.identity.GetDashboardIdentityStatistics(ctx,staffID,timezone,periodDays);if err!=nil{return domain.DashboardStatistics{},err}
 result:=snapshot.Statistics;result.Timezone=timezone
 if result.GeneratedAt.IsZero(){result.GeneratedAt=time.Now().UTC()}
 if s.learning==nil{return domain.DashboardStatistics{},domain.ErrInvalidState}
 if err:=s.learning.AddLearningAnalytics(ctx,snapshot.StudentIDs,timezone,&result);err!=nil{return domain.DashboardStatistics{},err}
 return result,nil
}
