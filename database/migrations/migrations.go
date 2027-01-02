package migrations

import "go.laravel.com/db"

var All = []db.Migration{
	{Name: "2026_12_25_000001_create_admin_users_table", Run: createAdminUsersTable},
	{Name: "2026_12_25_000002_create_admin_sessions_table", Run: createAdminSessionsTable},
	{Name: "2026_12_25_000003_create_admin_roles_table", Run: createAdminRolesTable},
	{Name: "2026_12_25_000004_create_admin_positions_table", Run: createAdminPositionsTable},
	{Name: "2026_12_25_000005_create_admin_departments_table", Run: createAdminDepartmentsTable},
	{Name: "2026_12_25_000006_create_admin_menus_table", Run: createAdminMenusTable},
	{Name: "2026_12_25_000007_create_admin_login_logs_table", Run: createAdminLoginLogsTable},
	{Name: "2026_12_25_000008_create_admin_operation_logs_table", Run: createAdminOperationLogsTable},
	{Name: "2026_12_25_000009_create_admin_files_table", Run: createAdminFilesTable},
	{Name: "2026_12_25_000010_create_admin_attachments_table", Run: createAdminAttachmentsTable},
	{Name: "2026_12_25_000011_create_admin_messages_table", Run: createAdminMessagesTable},
	{Name: "2026_12_25_000012_create_admin_notifications_table", Run: createAdminNotificationsTable},
	{Name: "2026_12_25_000020_create_admin_transfers_table", Run: createAdminTransfersTable},
	{Name: "2026_12_25_000021_create_admin_attachment_categories_table", Run: createAdminAttachmentCategoriesTable},
	{Name: "2026_12_25_000030_create_admin_tasks_table", Run: createAdminTasksTable},
	{Name: "2026_12_25_000031_create_admin_task_logs_table", Run: createAdminTaskLogsTable},
	{Name: "2026_12_25_000040_create_admin_settings_table", Run: createAdminSettingsTable},
	{Name: "2026_12_25_000043_create_admin_mail_logs_table", Run: createAdminMailLogsTable},
	{Name: "2026_12_27_000001_create_admin_attachment_shares_table", Run: createAdminAttachmentSharesTable},
	{Name: "2026_12_28_000002_create_admin_alerts_table", Run: createAdminAlertsTable},
	{Name: "2026_12_28_000003_create_admin_alert_actions_table", Run: createAdminAlertActionsTable},
	{Name: "2026_12_28_000004_create_admin_telegram_messages_table", Run: createAdminTelegramMessagesTable},
	{Name: "2027_01_02_000001_create_admin_devices_table", Run: createAdminDevicesTable},
	{Name: "2027_01_02_000002_create_admin_device_days_table", Run: createAdminDeviceDaysTable},
	{Name: "2027_01_02_000003_create_admin_device_users_table", Run: createAdminDeviceUsersTable},
	{Name: "2027_01_02_000004_create_admin_client_errors_table", Run: createAdminClientErrorsTable},
}
