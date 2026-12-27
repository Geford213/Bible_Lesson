package repository

import (
 "context"
 "github.com/Quantum103/Tele_arch/lessons/internal/clients"
 "github.com/jackc/pgx/v5/pgxpool"
)

type CourseEnrollmentUserService interface {
 GetLearningContext(context.Context, int64) (clients.StudentLearningContext, error)
 EnsureCuratorAssignment(context.Context, int64) (int64, error)
}
func NewCourseEnrollmentRepositoryWithUserService(studentPool, systemPool *pgxpool.Pool, users CourseEnrollmentUserService) *CourseEnrollmentRepository {
 return &CourseEnrollmentRepository{pool:newScopedPoolWithPools(studentPool,systemPool),users:users}
}
