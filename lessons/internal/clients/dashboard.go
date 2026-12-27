package clients
import "github.com/Quantum103/Tele_arch/lessons/internal/domain"
type DashboardIdentitySnapshot struct {
 Statistics domain.DashboardStatistics `json:"statistics"`
 StudentIDs []int64 `json:"student_ids"`
}
