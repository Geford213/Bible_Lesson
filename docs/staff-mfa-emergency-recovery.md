# Аварийное восстановление MFA сотрудника

## Назначение и ограничения

Этот порядок предназначен только для случая, когда уполномоченный администратор потерял и TOTP-устройство, и все резервные коды, а восстановить доступ через другого администратора невозможно.

**Публичного аварийного endpoint нет и не должно быть.** Операция выполняется оператором, который уже прошёл независимую проверку личности и имеет прямой административный доступ к серверу и PostgreSQL. Доступ через обычную учётную запись приложения, Telegram, frontend или HTTP API для этой процедуры не подходит.

Для обычного восстановления используйте штатный административный сброс MFA другим администратором.

## Обязательные действия оператора

1. Получить заявку/инцидент с номером и зафиксировать личность заявителя независимым каналом, не используя только email или сведения из приложения.
2. Войти на сервер по SSH под персональной операторской учётной записью с разрешённым доступом к PostgreSQL. Не передавать пароль БД сотруднику, которому восстанавливают доступ.
3. Убедиться, что целевой ID и email относятся к нужной активной учётной записи, и что у неё действительно назначена роль `administrator`.
4. Сохранить номер заявки, ФИО/логин оператора и причину. Не записывать в заявку TOTP-секреты, OTP, recovery-коды, пароли или ключи шифрования.
5. Выполнить транзакцию ниже через локальный `psql`, под штатной операторской ролью БД. Подставить числовой ID, идентификатор заявки и подтверждённую личность оператора.
6. Проверить, что UPDATE изменил ровно одну строку и что сессии, challenges и recovery-коды удалены/отозваны. При любом несоответствии выполнить ROLLBACK.
7. Сообщить сотруднику, что при следующем входе по паролю ему будет показан новый TOTP для регистрации и новые одноразовые recovery-коды. Полная сессия не появится до подтверждения нового TOTP.
8. Проверить появление записи в `audit_events` и сохранить номер заявки вместе с результатом операции.

## SQL-шаблон

Выполнять локально на сервере через `psql`. Не запускать через публичный API. Замените значения `<...>` до выполнения; строка причины должна содержать 10–500 символов.

```sql
BEGIN;

-- Сериализовать операции управления ролями и MFA на время ручного сброса.
SELECT id
FROM staff_roles
WHERE role_code = 'administrator'
FOR UPDATE;

-- Оператор обязан визуально сверить ID, email, статус и роль в результате.
SELECT account.id, account.email, account.account_status, account.mfa_enabled,
       role.role_code
FROM staff_accounts account
JOIN staff_role_assignments assignment
  ON assignment.staff_id = account.id AND assignment.revoked_at IS NULL
JOIN staff_roles role ON role.id = assignment.role_id
WHERE account.id = <TARGET_STAFF_ID>
  AND role.role_code = 'administrator'
FOR UPDATE OF account, assignment;

-- Если выше нет ровно целевой активной admin-записи — немедленно ROLLBACK.
DELETE FROM staff_mfa_challenges
WHERE staff_id = <TARGET_STAFF_ID>;

DELETE FROM staff_mfa_recovery_codes
WHERE staff_id = <TARGET_STAFF_ID>;

-- Аннулировать ожидающую замену устройства и удалить её pending ciphertext.
UPDATE staff_mfa_device_rotations
SET status = 'cancelled',
    pending_secret_ciphertext = NULL,
    finished_at = now()
WHERE staff_id = <TARGET_STAFF_ID>
  AND status = 'pending';

UPDATE staff_accounts
SET mfa_enabled = FALSE,
    mfa_secret_ciphertext = NULL,
    mfa_enabled_at = NULL,
    mfa_recovery_codes_rotated_at = NULL,
    mfa_last_counter = -1,
    mfa_challenge_last_issued_at = NULL,
    mfa_last_reset_at = now(),
    mfa_last_reset_by_staff_id = NULL,
    mfa_last_reset_reason = '<10–500 chars: ticket <TICKET_ID>; operator <VERIFIED_OPERATOR_ID>; independently verified identity>',
    updated_at = now()
WHERE id = <TARGET_STAFF_ID>
  AND account_status = 'active'
  AND EXISTS (
      SELECT 1
      FROM staff_role_assignments assignment
      JOIN staff_roles role ON role.id = assignment.role_id
      WHERE assignment.staff_id = staff_accounts.id
        AND assignment.revoked_at IS NULL
        AND role.role_code = 'administrator'
  );

-- UPDATE выше обязан показать UPDATE 1. Иначе ROLLBACK.
UPDATE staff_sessions
SET revoked_at = now()
WHERE staff_id = <TARGET_STAFF_ID>
  AND revoked_at IS NULL;

-- Здесь actor_staff_id NULL намеренно: оператор не является приложенческим staff.
-- Его подтверждённая внешняя личность и заявка фиксируются в details.
INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
VALUES (
    NULL,
    'staff.mfa.reset.operator',
    'staff_account',
    <TARGET_STAFF_ID>,
    jsonb_build_object(
        'method', 'direct_server_operator',
        'operator_identity', '<VERIFIED_OPERATOR_ID>',
        'ticket_id', '<TICKET_ID>',
        'reason', '<10–500 chars: independently verified loss of authenticator and recovery codes>',
        'totp_secret_deleted', TRUE,
        'totp_counter_reset', TRUE,
        'sessions_revoked', TRUE,
        'recovery_codes_deleted', TRUE,
        'challenges_invalidated', TRUE,
        'pending_rotations_invalidated', TRUE
    )
);

COMMIT;
```

## После операции

- Следующий password login должен вернуть challenge типа enrollment, новый секрет и стандартный URI с `period=30`.
- Никакая старая сессия не остаётся активной.
- Старый TOTP-секрет, recovery-коды и challenges удалены; pending-замены переведены в cancelled, их зашифрованные секреты удалены.
- Новый сотруднический session будет создан только после успешной проверки нового TOTP.
- Автор последнего сброса в интерфейсе будет отображён как «Оператор (вручную)»; подробности и внешняя личность находятся в `audit_events`.
- Если понадобится ещё одно аварийное действие, создайте отдельную заявку и отдельную запись аудита. Не обходите транзакцию и не меняйте `mfa_enabled` отдельно от удаления секретов, challenge/recovery-кодов и отзыва сессий.

Эта процедура не является способом штатного сброса и не должна выполняться по просьбе, пришедшей только из приложения или от сотрудника через непроверенный канал.
