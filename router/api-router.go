package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"

	// Import oauth package to register providers via init()
	_ "github.com/QuantumNous/new-api/oauth"

	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
)

func SetApiRouter(router *gin.Engine) {
	apiRouter := router.Group("/api")
	apiRouter.Use(middleware.RouteTag("api"))
	apiRouter.Use(gzip.Gzip(gzip.DefaultCompression))
	apiRouter.Use(middleware.BodyStorageCleanup()) // 清理请求体存储
	apiRouter.Use(middleware.GlobalAPIRateLimit())
	anonymousRequestBodyLimit := middleware.AnonymousRequestBodyLimit()
	{
		apiRouter.GET("/setup", controller.GetSetup)
		apiRouter.POST("/setup", anonymousRequestBodyLimit, controller.PostSetup)
		apiRouter.GET("/status", controller.GetStatus)
		apiRouter.GET("/acu-runtime/release", controller.GetRuntimeRelease)
		apiRouter.GET("/acu-runtime/download/:platform", controller.DownloadRuntime)
		apiRouter.GET("/acu-quick-start/media/:filename", controller.GetAcuQuickStartMedia)
		apiRouter.GET("/uptime/status", controller.GetUptimeKumaStatus)
		apiRouter.GET("/models", middleware.UserAuth(), controller.DashboardListModels)
		apiRouter.GET("/status/test", middleware.AdminAuth(), controller.TestStatus)
		apiRouter.GET("/notice", controller.GetNotice)
		apiRouter.GET("/user-agreement", controller.GetUserAgreement)
		apiRouter.GET("/privacy-policy", controller.GetPrivacyPolicy)
		apiRouter.GET("/about", controller.GetAbout)
		//apiRouter.GET("/midjourney", controller.GetMidjourney)
		apiRouter.GET("/home_page_content", controller.GetHomePageContent)
		apiRouter.GET("/pricing", middleware.HeaderNavModuleAuth("pricing"), controller.GetPricing)
		apiRouter.GET("/pricing/model-probe-summary", middleware.HeaderNavModuleAuth("pricing"), controller.GetACUModelProbeSummary)
		apiRouter.GET("/pricing/acu-selection-corridor", middleware.HeaderNavModuleAuth("pricing"), controller.GetACUSelectionCorridor)
		apiRouter.GET("/pricing/acu-selection-corridor/token/:tokenId", middleware.UserAuth(), controller.GetACUTokenSelectionCorridor)
		perfMetricsRoute := apiRouter.Group("/perf-metrics")
		perfMetricsRoute.Use(middleware.HeaderNavModulePublicOrUserAuth("pricing"))
		{
			perfMetricsRoute.GET("/summary", controller.GetPerfMetricsSummary)
			perfMetricsRoute.GET("", controller.GetPerfMetrics)
		}
		apiRouter.GET("/rankings", middleware.HeaderNavModuleAuth("rankings"), controller.GetRankings)
		apiRouter.GET("/auth/captcha", middleware.AuthCaptchaRateLimit(), middleware.DisableCache(), controller.GetAuthCaptcha)
		apiRouter.GET("/verification", middleware.EmailVerificationRateLimit(), controller.AuthEmailProtection("register-email"), controller.SendEmailVerification)
		apiRouter.GET("/reset_password", middleware.AuthResetRateLimit(), controller.AuthEmailProtection("reset-email"), controller.SendPasswordResetEmail)
		apiRouter.POST("/user/reset", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, controller.ResetPassword)
		// OAuth routes - specific routes must come before :provider wildcard
		apiRouter.POST("/oauth/state", middleware.CriticalRateLimit(), middleware.DisableCache(), middleware.TryUserAuth(), anonymousRequestBodyLimit, controller.GenerateOAuthCode)
		apiRouter.POST("/oauth/email/bind", middleware.UserAuth(), middleware.CriticalRateLimit(), controller.EmailBind)
		// Non-standard OAuth (WeChat, Telegram) - keep original routes
		apiRouter.GET("/oauth/wechat", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.WeChatAuth)
		apiRouter.POST("/oauth/wechat/bind", middleware.UserAuth(), middleware.CriticalRateLimit(), controller.WeChatBind)
		apiRouter.GET("/oauth/telegram/login", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.TelegramLogin)
		apiRouter.POST("/oauth/telegram/bind/start", middleware.UserAuth(), middleware.CriticalRateLimit(), middleware.DisableCache(), controller.TelegramBindStart)
		apiRouter.GET("/oauth/telegram/bind/:flow_token", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.TelegramBind)
		// Standard OAuth providers (GitHub, Discord, OIDC, LinuxDO) - unified route
		apiRouter.GET("/oauth/:provider", middleware.CriticalRateLimit(), middleware.DisableCache(), middleware.TryUserAuth(), controller.HandleOAuth)
		apiRouter.GET("/ratio_config", middleware.CriticalRateLimit(), controller.GetRatioConfig)

		apiRouter.POST("/stripe/webhook", anonymousRequestBodyLimit, controller.StripeWebhook)
		apiRouter.POST("/creem/webhook", anonymousRequestBodyLimit, controller.CreemWebhook)
		apiRouter.POST("/waffo/webhook", anonymousRequestBodyLimit, controller.WaffoWebhook)
		// :env separates test vs prod URLs so the operator can register each
		// in Pancake's matching webhook slot; handler enforces env match.
		apiRouter.POST("/waffo-pancake/webhook/:env", anonymousRequestBodyLimit, controller.WaffoPancakeWebhook)

		// Universal secure verification routes
		apiRouter.POST("/verify", middleware.UserAuth(), middleware.CriticalRateLimit(), middleware.DisableCache(), controller.UniversalVerify)

		userRoute := apiRouter.Group("/user")
		{
			userRoute.POST("/auth/refresh", middleware.SessionCookieOriginGuard(), middleware.CriticalRateLimit(), middleware.DisableCache(), controller.RefreshAuth)
			userRoute.POST("/auth/logout", middleware.SessionCookieOriginGuard(), middleware.CriticalRateLimit(), middleware.DisableCache(), controller.AuthLogout)
			userRoute.POST("/register", middleware.AuthRegisterRateLimit(), anonymousRequestBodyLimit, controller.Register)
			userRoute.POST("/login", middleware.AuthLoginRateLimit(), middleware.DisableCache(), anonymousRequestBodyLimit, controller.Login)
			userRoute.POST("/login/2fa", middleware.CriticalRateLimit(), middleware.DisableCache(), anonymousRequestBodyLimit, controller.Verify2FALogin)
			userRoute.POST("/passkey/login/begin", middleware.CriticalRateLimit(), middleware.DisableCache(), anonymousRequestBodyLimit, controller.PasskeyLoginBegin)
			userRoute.POST("/passkey/login/finish", middleware.CriticalRateLimit(), middleware.DisableCache(), anonymousRequestBodyLimit, controller.PasskeyLoginFinish)
			//userRoute.POST("/tokenlog", middleware.CriticalRateLimit(), controller.TokenLog)
			userRoute.POST("/epay/notify", anonymousRequestBodyLimit, controller.EpayNotify)
			userRoute.GET("/epay/notify", controller.EpayNotify)
			userRoute.GET("/groups", controller.GetUserGroups)
			userRoute.POST("/migration/export", middleware.RootAuth(), middleware.CriticalRateLimit(), controller.ExportConsoleMigrationUsers)
			userRoute.POST("/migration/import", middleware.RootAuth(), middleware.CriticalRateLimit(), controller.ImportConsoleMigrationUsers)
			userRoute.POST("/id-migration", middleware.RootAuth(), middleware.CriticalRateLimit(), controller.ConsoleUserIDMigration)

			selfRoute := userRoute.Group("/")
			selfRoute.Use(middleware.UserAuth())
			{
				selfRoute.GET("/sessions", middleware.DisableCache(), controller.GetLoginSessions)
				selfRoute.DELETE("/sessions/:sid", middleware.DisableCache(), controller.DeleteLoginSession)
				selfRoute.POST("/sessions/revoke-others", middleware.DisableCache(), controller.RevokeOtherLoginSessions)
				selfRoute.GET("/self/groups", controller.GetUserGroups)
				selfRoute.GET("/self", controller.GetSelf)
				selfRoute.GET("/models", controller.GetUserModels)
				selfRoute.GET("/self/acu-routing-catalog", middleware.DisableCache(), controller.GetACURoutingCatalog)
				selfRoute.GET("/self/acu-conversation-options", middleware.DisableCache(), controller.GetACUConversationOptions)
				selfRoute.GET("/self/acu-advisor", middleware.DisableCache(), controller.GetPrivateACUAdvisors)
				selfRoute.GET("/self/acu-work-review", middleware.DisableCache(), controller.GetACUWorkReview)
				selfRoute.GET("/self/acu-advisor/notifications", middleware.DisableCache(), controller.GetPrivateACUAdvisorNotifications)
				selfRoute.POST("/self/acu-advisor/notifications/read-all", middleware.DisableCache(), controller.MarkAllPrivateACUAdvisorNotificationsRead)
				selfRoute.POST("/self/acu-advisor/:advisor_id/read", middleware.DisableCache(), controller.MarkPrivateACUAdvisorNotificationRead)
				selfRoute.GET("/self/acu-advisor/notification-preferences", middleware.DisableCache(), controller.GetPrivateACUAdvisorNotificationPreferences)
				selfRoute.PUT("/self/acu-advisor/notification-preferences", middleware.DisableCache(), controller.UpdatePrivateACUAdvisorNotificationPreferences)
				selfRoute.GET("/self/acu-memory", middleware.DisableCache(), controller.GetPrivateACUMemoryForUser)
				selfRoute.GET("/self/acu-preference-profile", middleware.DisableCache(), controller.GetPrivateACUPreferenceProfile)
				selfRoute.GET("/self/acu-preference-wiki", middleware.DisableCache(), controller.GetACUPreferenceWiki)
				selfRoute.GET("/self/acu-team-preferences", middleware.DisableCache(), controller.GetPrivateACUTeamPreferences)
				selfRoute.GET("/self/acu-account-overview", middleware.DisableCache(), controller.GetACUAccountOverview)
				selfRoute.GET("/self/acu-preference-library", middleware.DisableCache(), controller.GetPrivateACUPreferenceLibrary)
				selfRoute.GET("/self/acu-preference-controls", middleware.DisableCache(), controller.PrivateACUPreferenceControls)
				selfRoute.PUT("/self/acu-preference-controls/:preference_id", middleware.DisableCache(), controller.PrivateACUPreferenceControls)
				selfRoute.GET("/self/acu-preference-activity", middleware.DisableCache(), controller.GetPrivateACUPreferenceActivity)
				selfRoute.GET("/self/acu-private-usage", middleware.DisableCache(), controller.GetPrivateACUUsageSummaryForUser)
				selfRoute.GET("/self/acu-learning-runs/:run_id", middleware.DisableCache(), controller.GetPrivateACULearningRunDetailForUser)
				selfRoute.GET("/self/acu-learning-runs", middleware.DisableCache(), controller.GetPrivateACULearningRunsForUser)
				selfRoute.PUT("/self/acu-advisor/settings", middleware.DisableCache(), controller.UpdatePrivateACUUserConfig)
				selfRoute.GET("/self/acu-advisor/settings", middleware.DisableCache(), controller.GetPrivateACUUserConfig)
				selfRoute.GET("/self/acu-film", middleware.DisableCache(), controller.GetPrivateACUFilmForUser)
				selfRoute.POST("/self/acu-advisor/:advisor_id/feedback", middleware.DisableCache(), controller.UpdatePrivateACUAdvisorFeedback)
				selfRoute.PUT("/self", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.UpdateSelf)
				selfRoute.DELETE("/self", controller.DeleteSelf)
				selfRoute.GET("/token", middleware.DisableCache(), controller.GenerateAccessToken)
				selfRoute.GET("/passkey", controller.PasskeyStatus)
				selfRoute.POST("/passkey/register/begin", middleware.DisableCache(), controller.PasskeyRegisterBegin)
				selfRoute.POST("/passkey/register/finish", middleware.DisableCache(), controller.PasskeyRegisterFinish)
				selfRoute.POST("/passkey/verify/begin", middleware.DisableCache(), controller.PasskeyVerifyBegin)
				selfRoute.POST("/passkey/verify/finish", middleware.DisableCache(), controller.PasskeyVerifyFinish)
				selfRoute.DELETE("/passkey", middleware.DisableCache(), controller.PasskeyDelete)
				selfRoute.GET("/aff", controller.GetAffCode)
				selfRoute.GET("/topup/info", controller.GetTopUpInfo)
				selfRoute.GET("/topup/self", controller.GetUserTopUps)
				selfRoute.POST("/topup", middleware.CriticalRateLimit(), controller.TopUp)
				selfRoute.POST("/pay", middleware.CriticalRateLimit(), controller.RequestEpay)
				selfRoute.POST("/amount", controller.RequestAmount)
				selfRoute.POST("/stripe/pay", middleware.CriticalRateLimit(), controller.RequestStripePay)
				selfRoute.POST("/stripe/amount", controller.RequestStripeAmount)
				selfRoute.POST("/creem/pay", middleware.CriticalRateLimit(), controller.RequestCreemPay)
				selfRoute.POST("/waffo/amount", controller.RequestWaffoAmount)
				selfRoute.POST("/waffo/pay", middleware.CriticalRateLimit(), controller.RequestWaffoPay)
				selfRoute.POST("/waffo-pancake/amount", controller.RequestWaffoPancakeAmount)
				selfRoute.POST("/waffo-pancake/pay", middleware.CriticalRateLimit(), controller.RequestWaffoPancakePay)
				selfRoute.POST("/aff_transfer", controller.TransferAffQuota)
				selfRoute.PUT("/setting", controller.UpdateUserSetting)

				// 2FA routes
				selfRoute.GET("/2fa/status", controller.Get2FAStatus)
				selfRoute.POST("/2fa/setup", middleware.DisableCache(), controller.Setup2FA)
				selfRoute.POST("/2fa/enable", middleware.DisableCache(), controller.Enable2FA)
				selfRoute.POST("/2fa/disable", middleware.DisableCache(), controller.Disable2FA)
				selfRoute.POST("/2fa/backup_codes", middleware.DisableCache(), controller.RegenerateBackupCodes)

				// Check-in routes
				selfRoute.GET("/checkin", controller.GetCheckinStatus)
				selfRoute.POST("/checkin", middleware.TurnstileCheck(), controller.DoCheckin)

				// Custom OAuth bindings
				selfRoute.GET("/oauth/bindings", controller.GetUserOAuthBindings)
				selfRoute.DELETE("/oauth/bindings/:provider_id", controller.UnbindCustomOAuth)
			}

			adminRoute := userRoute.Group("/")
			adminRoute.Use(middleware.AdminAuth())
			{
				adminRoute.GET("/", controller.GetAllUsers)
				adminRoute.GET("/topup", controller.GetAllTopUps)
				adminRoute.POST("/topup/complete", controller.AdminCompleteTopUp)
				adminRoute.GET("/search", controller.SearchUsers)
				adminRoute.GET("/label-groups", controller.GetUserLabelGroups)
				adminRoute.PUT("/label-groups", controller.ChangeUserLabelGroup)
				adminRoute.PUT("/:id/label-group", controller.AssignUserLabelGroup)
				adminRoute.GET("/:id/oauth/bindings", controller.GetUserOAuthBindingsByAdmin)
				adminRoute.DELETE("/:id/oauth/bindings/:provider_id", controller.UnbindCustomOAuthByAdmin)
				adminRoute.DELETE("/:id/bindings/:binding_type", controller.AdminClearUserBinding)
				adminRoute.GET("/:id", controller.GetUser)
				adminRoute.POST("/", controller.CreateUser)
				adminRoute.POST("/manage", controller.ManageUser)
				adminRoute.PUT("/", controller.UpdateUser)
				adminRoute.DELETE("/:id", controller.DeleteUser)
				adminRoute.DELETE("/:id/reset_passkey", controller.AdminResetPasskey)

				// Admin 2FA routes
				adminRoute.GET("/2fa/stats", controller.Admin2FAStats)
				adminRoute.DELETE("/:id/2fa", controller.AdminDisable2FA)
			}
		}

		// Subscription billing (plans, purchase, admin management)
		subscriptionRoute := apiRouter.Group("/subscription")
		subscriptionRoute.Use(middleware.UserAuth())
		{
			subscriptionRoute.GET("/plans", controller.GetSubscriptionPlans)
			subscriptionRoute.GET("/self", controller.GetSubscriptionSelf)
			subscriptionRoute.PUT("/self/preference", controller.UpdateSubscriptionPreference)
			subscriptionRoute.POST("/balance/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestBalancePay)
			subscriptionRoute.POST("/epay/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestEpay)
			subscriptionRoute.POST("/stripe/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestStripePay)
			subscriptionRoute.POST("/creem/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestCreemPay)
			subscriptionRoute.POST("/waffo-pancake/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestWaffoPancakePay)
		}
		subscriptionAdminRoute := apiRouter.Group("/subscription/admin")
		subscriptionAdminRoute.Use(middleware.AdminAuth())
		{
			subscriptionAdminRoute.GET("/plans", controller.AdminListSubscriptionPlans)
			subscriptionAdminRoute.POST("/plans", controller.AdminCreateSubscriptionPlan)
			subscriptionAdminRoute.PUT("/plans/:id", controller.AdminUpdateSubscriptionPlan)
			subscriptionAdminRoute.PATCH("/plans/:id", controller.AdminUpdateSubscriptionPlanStatus)
			subscriptionAdminRoute.POST("/bind", controller.AdminBindSubscription)
			subscriptionAdminRoute.POST("/plans/:id/subscriptions/reset", controller.AdminResetPlanSubscriptions)

			// User subscription management (admin)
			subscriptionAdminRoute.GET("/users/:id/subscriptions", controller.AdminListUserSubscriptions)
			subscriptionAdminRoute.POST("/users/:id/subscriptions", controller.AdminCreateUserSubscription)
			subscriptionAdminRoute.POST("/users/:id/subscriptions/reset", controller.AdminResetUserSubscriptionsByPlan)
			subscriptionAdminRoute.POST("/user_subscriptions/:id/invalidate", controller.AdminInvalidateUserSubscription)
			subscriptionAdminRoute.DELETE("/user_subscriptions/:id", controller.AdminDeleteUserSubscription)
		}
		apiRouter.GET("/acu/private/admin/memory", middleware.DisableCache(), middleware.RootAuth(), controller.GetACUMemAdminMemory)
		privateACUAdminRoute := apiRouter.Group("/admin/acu-private")
		{
			privateACUAdminRoute.GET("/prompts", middleware.AdminAuth(), controller.GetPrivateACUPrompts)
			privateACUAdminRoute.PUT("/runtime", middleware.AdminAuth(), controller.SavePrivateACURuntime)
			privateACUAdminRoute.PUT("/user-config", middleware.AdminAuth(), controller.UpdatePrivateACUUserConfigAdmin)
			privateACUAdminRoute.GET("/user-configs", middleware.AdminAuth(), controller.GetPrivateACUUserConfigs)
			privateACUAdminRoute.GET("/memory", middleware.AdminAuth(), controller.GetPrivateACUMemory)
			privateACUAdminRoute.GET("/film", middleware.AdminAuth(), controller.GetPrivateACUFilmStatus)
			privateACUAdminRoute.GET("/access", middleware.AdminAuth(), controller.GetPrivateACUPOCAccess)
			privateACUAdminRoute.PUT("/access", middleware.RootAuth(), controller.SavePrivateACUPOCAccess)
			privateACUAdminRoute.GET("/experiences", middleware.AdminAuth(), controller.GetPrivateACUExperiences)
			privateACUAdminRoute.GET("/experiences/:experienceId", middleware.AdminAuth(), controller.GetPrivateACUExperienceDetail)
			privateACUAdminRoute.GET("/learning-runs", middleware.AdminAuth(), controller.GetPrivateACULearningRuns)
			privateACUAdminRoute.GET("/learning-runs/:runId", middleware.AdminAuth(), controller.GetPrivateACULearningRunDetail)
			privateACUAdminRoute.GET("/learning-runs/:runId/media/:mediaId", middleware.AdminAuth(), controller.GetPrivateACULearningRunMedia)
			privateACUAdminRoute.GET("/usage", middleware.AdminAuth(), controller.GetPrivateACUUsage)
			privateACUAdminRoute.GET("/advisors", middleware.AdminAuth(), controller.GetPrivateACUAdvisorsByUserID)
			privateACUAdminRoute.PUT("/prompts", middleware.RootAuth(), controller.SavePrivateACUPrompts)
			privateACUAdminRoute.POST("/prompts/reset", middleware.RootAuth(), controller.ResetPrivateACUPrompts)
		}

		// Subscription payment callbacks (no auth)
		apiRouter.POST("/subscription/epay/notify", anonymousRequestBodyLimit, controller.SubscriptionEpayNotify)
		apiRouter.GET("/subscription/epay/notify", controller.SubscriptionEpayNotify)
		apiRouter.GET("/subscription/epay/return", controller.SubscriptionEpayReturn)
		apiRouter.POST("/subscription/epay/return", anonymousRequestBodyLimit, controller.SubscriptionEpayReturn)
		adminOptionRoute := apiRouter.Group("/option")
		adminOptionRoute.Use(middleware.AdminAuth())
		{
			adminOptionRoute.GET("/acu-routing-policy", controller.GetACUGlobalRoutingPolicy)
			adminOptionRoute.GET("/acu-retail-pricing", middleware.DisableCache(), controller.GetACURetailPricing)
			adminOptionRoute.GET("/acu-retail-pricing-report", middleware.DisableCache(), controller.GetACURetailPricingReport)
			adminOptionRoute.GET("/acu-retail-probe-cost", middleware.DisableCache(), controller.GetACURetailProbeCost)
			adminOptionRoute.GET("/acu-retail-profile-ranks", middleware.DisableCache(), controller.GetACURetailProfileRanks)
			adminOptionRoute.GET("/acu-retail-media-economics", middleware.DisableCache(), controller.GetACURetailMediaEconomics)
			adminOptionRoute.PUT("/acu-routing-policy/profile", controller.UpdateACUGlobalProfileRouting)
		}
		optionRoute := apiRouter.Group("/option")
		optionRoute.Use(middleware.RootAuth())
		{
			optionRoute.GET("/", controller.GetOptions)
			optionRoute.PUT("/", controller.UpdateOption)
			optionRoute.POST("/acu-quick-start-media", controller.UploadAcuQuickStartMedia)
			optionRoute.PUT("/acu-routing-policy", controller.UpdateACUGlobalRoutingPolicy)
			optionRoute.POST("/acu-retail-pricing", controller.PreviewACURetailPricing)
			optionRoute.GET("/acu-routing-utility-config", controller.GetACURoutingUtilityConfig)
			optionRoute.PUT("/acu-routing-utility-config", controller.UpdateACURoutingUtilityConfig)
			optionRoute.POST("/payment_compliance", controller.ConfirmPaymentCompliance)
			optionRoute.GET("/channel_affinity_cache", controller.GetChannelAffinityCacheStats)
			optionRoute.DELETE("/channel_affinity_cache", controller.ClearChannelAffinityCache)
			optionRoute.POST("/rest_model_ratio", controller.ResetModelRatio)
			optionRoute.GET("/waffo-pancake/catalog", controller.ListWaffoPancakeCatalog)
			optionRoute.POST("/waffo-pancake/pair", controller.CreateWaffoPancakePair)
			optionRoute.POST("/waffo-pancake/save", controller.SaveWaffoPancake)
			optionRoute.POST("/waffo-pancake/subscription-product", controller.CreateWaffoPancakeSubscriptionProduct)
			optionRoute.GET("/waffo-pancake/subscription-product-options", controller.ListWaffoPancakeSubscriptionProductOptions)
		}

		// Custom OAuth provider management (root only)
		customOAuthRoute := apiRouter.Group("/custom-oauth-provider")
		customOAuthRoute.Use(middleware.RootAuth())
		{
			customOAuthRoute.POST("/discovery", controller.FetchCustomOAuthDiscovery)
			customOAuthRoute.GET("/", controller.GetCustomOAuthProviders)
			customOAuthRoute.GET("/:id", controller.GetCustomOAuthProvider)
			customOAuthRoute.POST("/", controller.CreateCustomOAuthProvider)
			customOAuthRoute.PUT("/:id", controller.UpdateCustomOAuthProvider)
			customOAuthRoute.DELETE("/:id", controller.DeleteCustomOAuthProvider)
		}
		performanceRoute := apiRouter.Group("/performance")
		performanceRoute.Use(middleware.RootAuth())
		{
			performanceRoute.GET("/stats", controller.GetPerformanceStats)
			performanceRoute.DELETE("/disk_cache", controller.ClearDiskCache)
			performanceRoute.POST("/reset_stats", controller.ResetPerformanceStats)
			performanceRoute.POST("/gc", controller.ForceGC)
			performanceRoute.GET("/logs", controller.GetLogFiles)
			performanceRoute.DELETE("/logs", controller.CleanupLogFiles)
		}
		ratioSyncRoute := apiRouter.Group("/ratio_sync")
		ratioSyncRoute.Use(middleware.RootAuth())
		{
			ratioSyncRoute.GET("/channels", controller.GetSyncableChannels)
			ratioSyncRoute.POST("/fetch", controller.FetchUpstreamRatios)
		}
		registerChannelRoutes(apiRouter)
		registerAuthzRoutes(apiRouter)
		tokenRoute := apiRouter.Group("/token")
		tokenRoute.Use(middleware.UserAuth())
		{
			tokenRoute.GET("/", controller.GetAllTokens)
			tokenRoute.GET("/search", middleware.SearchRateLimit(), controller.SearchTokens)
			tokenRoute.GET("/:id/acu-profile-routing", middleware.DisableCache(), controller.GetACUTokenProfileRouting)
			tokenRoute.PUT("/:id/acu-profile-routing", middleware.DisableCache(), controller.UpdateACUTokenProfileRouting)
			tokenRoute.GET("/:id", controller.GetToken)
			tokenRoute.POST("/:id/key", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.GetTokenKey)
			tokenRoute.POST("/", controller.AddToken)
			tokenRoute.PUT("/", controller.UpdateToken)
			tokenRoute.DELETE("/:id", controller.DeleteToken)
			tokenRoute.POST("/batch", controller.DeleteTokenBatch)
			tokenRoute.POST("/batch/keys", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.GetTokenKeysBatch)
		}

		usageRoute := apiRouter.Group("/usage")
		usageRoute.Use(middleware.CORS(), middleware.CriticalRateLimit())
		{
			tokenUsageRoute := usageRoute.Group("/token")
			tokenUsageRoute.Use(middleware.TokenAuthReadOnly())
			{
				tokenUsageRoute.GET("/", controller.GetTokenUsage)
			}
		}

		redemptionRoute := apiRouter.Group("/redemption")
		redemptionRoute.Use(middleware.AdminAuth())
		{
			redemptionRoute.GET("/", controller.GetAllRedemptions)
			redemptionRoute.GET("/search", controller.SearchRedemptions)
			redemptionRoute.GET("/:id", controller.GetRedemption)
			redemptionRoute.POST("/", controller.AddRedemption)
			redemptionRoute.PUT("/", controller.UpdateRedemption)
			redemptionRoute.DELETE("/invalid", controller.DeleteInvalidRedemption)
			redemptionRoute.DELETE("/:id", controller.DeleteRedemption)
		}
		logRoute := apiRouter.Group("/log")
		logRoute.GET("/", middleware.AdminAuth(), controller.GetAllLogs)
		logRoute.GET("/stat", middleware.AdminAuth(), controller.GetLogsStat)
		logRoute.GET("/self/stat", middleware.UserAuth(), controller.GetLogsSelfStat)
		logRoute.GET("/channel_affinity_usage_cache", middleware.AdminAuth(), controller.GetChannelAffinityUsageCacheStats)
		logRoute.GET("/search", middleware.AdminAuth(), controller.SearchAllLogs)
		logRoute.POST("/migration/export", middleware.RootAuth(), middleware.CriticalRateLimit(), controller.ExportConsoleMigrationHistory)
		logRoute.POST("/migration/import", middleware.RootAuth(), middleware.CriticalRateLimit(), controller.ImportConsoleMigrationHistory)
		logRoute.GET("/migration/target", middleware.RootAuth(), middleware.SearchRateLimit(), controller.GetConsoleMigrationHistoryTarget)
		logRoute.GET("/self", middleware.UserAuth(), controller.GetUserLogs)
		logRoute.GET("/self/search", middleware.UserAuth(), middleware.SearchRateLimit(), controller.SearchUserLogs)
		logRoute.GET("/self/acu-session-trace/:identifier", middleware.UserAuth(), middleware.DisableCache(), controller.GetACUSessionTrace)
		logRoute.GET("/self/acu-delivery/:identifier", middleware.UserAuth(), middleware.SearchRateLimit(), middleware.DisableCache(), controller.GetACULogDelivery)
		logRoute.POST("/acu-finance-report", middleware.DisableCache(), middleware.RootAuth(), controller.StartACUFinanceReport)
		logRoute.GET("/acu-finance-report/:id", middleware.DisableCache(), middleware.RootAuth(), controller.GetACUFinanceReport)
		logRoute.GET("/acu-profile-period-cost", middleware.RootAuth(), middleware.SearchRateLimit(), middleware.DisableCache(), controller.GetACULogProfileCost)
		logRoute.GET("/self/acu-work-timeline", middleware.UserAuth(), middleware.DisableCache(), controller.GetACUWorkTimeline)
		logRoute.GET("/acu-channel-monitor", middleware.UserAuth(), middleware.DisableCache(), controller.GetACUChannelMonitor)
		logRoute.GET("/acu-channel-monitor/supplier-balances", middleware.RootAuth(), middleware.DisableCache(), controller.ACUSupplierBalances)
		logRoute.GET("/acu-channel-monitor/supplier-economics", middleware.RootAuth(), middleware.DisableCache(), controller.ACUSupplierEconomics)
		logRoute.GET("/acu-channel-monitor/supplier-user-charges", middleware.RootAuth(), middleware.DisableCache(), controller.ACUSupplierUserCharges)
		logRoute.GET("/acu-channel-monitor/supplier-period-costs", middleware.RootAuth(), middleware.DisableCache(), controller.ACUSupplierPeriodCosts)
		logRoute.GET("/acu-channel-monitor/supplier-balances/:wallet/models", middleware.RootAuth(), middleware.DisableCache(), controller.ACUSupplierDetails)
		logRoute.GET("/acu-channel-monitor/supplier-balances/:wallet/calibrations", middleware.RootAuth(), middleware.DisableCache(), controller.ACUSupplierCalibrations)
		logRoute.PUT("/acu-channel-monitor/supplier-balances", middleware.RootAuth(), middleware.DisableCache(), controller.ACUSupplierBalances)
		logRoute.GET("/acu-channel-monitor/supplier-profiles", middleware.RootAuth(), middleware.DisableCache(), controller.ACUSupplierProfiles)
		logRoute.PUT("/acu-channel-monitor/supplier-profiles", middleware.RootAuth(), middleware.DisableCache(), controller.ACUSupplierProfiles)
		logRoute.POST("/acu-channel-monitor/veridrop", middleware.UserAuth(), middleware.CriticalRateLimit(), middleware.DisableCache(), controller.RunACUProfileVeridrop)
		logRoute.POST("/acu-channel-monitor/gpttesticu", middleware.UserAuth(), middleware.CriticalRateLimit(), middleware.DisableCache(), controller.RunACUProfileGpttesticu)
		logRoute.GET("/acu-channel-monitor/gpttesticu/:jobId", middleware.UserAuth(), middleware.DisableCache(), controller.GetACUProfileGpttesticu)
		logRoute.GET("/acu-channel-monitor/gpttesticu/history/:executionProfileId", middleware.UserAuth(), middleware.DisableCache(), controller.GetACUProfileGpttesticuHistory)
		logRoute.POST("/acu-channel-monitor/pause", middleware.AdminAuth(), controller.PauseACUChannel)
		logRoute.POST("/acu-channel-monitor/probe-all", middleware.RootAuth(), controller.TriggerACUFullPoolProbe)
		logRoute.PUT("/acu-channel-monitor/profile-note", middleware.AdminAuth(), middleware.DisableCache(), controller.UpdateACUProfilePublicNote)
		executionProfileRoute := apiRouter.Group("/log/acu-execution-profiles")
		executionProfileRoute.Use(middleware.RootAuth(), middleware.DisableCache())
		{
			executionProfileRoute.GET("", controller.GetACUExecutionProfiles)
			executionProfileRoute.POST("", controller.CreateACUExecutionProfile)
			executionProfileRoute.PUT("/:id", controller.UpdateACUExecutionProfile)
			executionProfileRoute.PATCH("/channels/:id", controller.UpdateACUChannelConnection)
			executionProfileRoute.PATCH("/:id/calibration", controller.ReconcileACUExecutionProfileCalibration)
			executionProfileRoute.POST("/probe", controller.ProbeACUExecutionProfile)
			executionProfileRoute.POST("/quick-add/discover", controller.QuickAddACUProviderDiscover)
			executionProfileRoute.POST("/quick-add/probe", controller.QuickAddACUProviderProbe)
			executionProfileRoute.POST("/quick-add/save", controller.QuickAddACUProviderSave)
		}

		systemTaskRoute := apiRouter.Group("/system-task")
		systemTaskRoute.Use(middleware.RootAuth())
		{
			systemTaskRoute.POST("/log-cleanup", controller.CreateLogCleanupSystemTask)
			systemTaskRoute.GET("/list", controller.ListSystemTasks)
			systemTaskRoute.GET("/current", controller.GetCurrentSystemTask)
			systemTaskRoute.GET("/:task_id", controller.GetSystemTask)
		}
		systemInfoRoute := apiRouter.Group("/system-info")
		systemInfoRoute.Use(middleware.RootAuth())
		{
			systemInfoRoute.GET("/instances", controller.ListSystemInstances)
			systemInfoRoute.DELETE("/stale-instances", controller.DeleteStaleSystemInstances)
			systemInfoRoute.DELETE("/instances/:node_name", controller.DeleteStaleSystemInstance)
		}

		dataRoute := apiRouter.Group("/data")
		dataRoute.GET("/", middleware.AdminAuth(), controller.GetAllQuotaDates)
		dataRoute.GET("/users", middleware.AdminAuth(), controller.GetQuotaDatesByUser)
		dataRoute.GET("/self", middleware.UserAuth(), controller.GetUserQuotaDates)
		dataRoute.GET("/flow", middleware.AdminAuth(), controller.GetAllFlowQuotaDates)
		dataRoute.GET("/flow/self", middleware.UserAuth(), controller.GetUserFlowQuotaDates)

		logRoute.Use(middleware.CORS(), middleware.CriticalRateLimit())
		{
			logRoute.GET("/token", middleware.TokenAuthReadOnly(), controller.GetLogByKey)
		}
		groupRoute := apiRouter.Group("/group")
		groupRoute.Use(middleware.AdminAuth())
		{
			groupRoute.GET("/", controller.GetGroups)
		}

		prefillGroupRoute := apiRouter.Group("/prefill_group")
		prefillGroupRoute.Use(middleware.AdminAuth())
		{
			prefillGroupRoute.GET("/", controller.GetPrefillGroups)
			prefillGroupRoute.POST("/", controller.CreatePrefillGroup)
			prefillGroupRoute.PUT("/", controller.UpdatePrefillGroup)
			prefillGroupRoute.DELETE("/:id", controller.DeletePrefillGroup)
		}

		mjRoute := apiRouter.Group("/mj")
		mjRoute.GET("/self", middleware.UserAuth(), controller.GetUserMidjourney)
		mjRoute.GET("/", middleware.AdminAuth(), controller.GetAllMidjourney)

		taskRoute := apiRouter.Group("/task")
		{
			taskRoute.GET("/self", middleware.UserAuth(), controller.GetUserTask)
			taskRoute.GET("/", middleware.AdminAuth(), controller.GetAllTask)
		}

		vendorRoute := apiRouter.Group("/vendors")
		vendorRoute.Use(middleware.AdminAuth())
		{
			vendorRoute.GET("/", controller.GetAllVendors)
			vendorRoute.GET("/search", controller.SearchVendors)
			vendorRoute.GET("/:id", controller.GetVendorMeta)
			vendorRoute.POST("/", controller.CreateVendorMeta)
			vendorRoute.PUT("/", controller.UpdateVendorMeta)
			vendorRoute.DELETE("/:id", controller.DeleteVendorMeta)
		}

		modelsRoute := apiRouter.Group("/models")
		modelsRoute.Use(middleware.AdminAuth())
		{
			modelsRoute.GET("/sync_upstream/preview", controller.SyncUpstreamPreview)
			modelsRoute.POST("/sync_upstream", controller.SyncUpstreamModels)
			modelsRoute.GET("/missing", controller.GetMissingModels)
			modelsRoute.GET("/", controller.GetAllModelsMeta)
			modelsRoute.GET("/search", controller.SearchModelsMeta)
			modelsRoute.GET("/:id", controller.GetModelMeta)
			modelsRoute.POST("/", controller.CreateModelMeta)
			modelsRoute.PUT("/", controller.UpdateModelMeta)
			modelsRoute.DELETE("/:id", controller.DeleteModelMeta)
		}

		// Deployments (model deployment management)
		deploymentsRoute := apiRouter.Group("/deployments")
		deploymentsRoute.Use(middleware.AdminAuth())
		{
			deploymentsRoute.GET("/settings", controller.GetModelDeploymentSettings)
			deploymentsRoute.POST("/settings/test-connection", controller.TestIoNetConnection)
			deploymentsRoute.GET("/", controller.GetAllDeployments)
			deploymentsRoute.GET("/search", controller.SearchDeployments)
			deploymentsRoute.POST("/test-connection", controller.TestIoNetConnection)
			deploymentsRoute.GET("/hardware-types", controller.GetHardwareTypes)
			deploymentsRoute.GET("/locations", controller.GetLocations)
			deploymentsRoute.GET("/available-replicas", controller.GetAvailableReplicas)
			deploymentsRoute.POST("/price-estimation", controller.GetPriceEstimation)
			deploymentsRoute.GET("/check-name", controller.CheckClusterNameAvailability)
			deploymentsRoute.POST("/", controller.CreateDeployment)

			deploymentsRoute.GET("/:id", controller.GetDeployment)
			deploymentsRoute.GET("/:id/logs", controller.GetDeploymentLogs)
			deploymentsRoute.GET("/:id/containers", controller.ListDeploymentContainers)
			deploymentsRoute.GET("/:id/containers/:container_id", controller.GetContainerDetails)
			deploymentsRoute.PUT("/:id", controller.UpdateDeployment)
			deploymentsRoute.PUT("/:id/name", controller.UpdateDeploymentName)
			deploymentsRoute.POST("/:id/extend", controller.ExtendDeployment)
			deploymentsRoute.DELETE("/:id", controller.DeleteDeployment)
		}
	}
}
