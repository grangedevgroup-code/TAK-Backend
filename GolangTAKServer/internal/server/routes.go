package server

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/web"
)

func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	var docs []routeDoc
	marti := func(p string, h http.HandlerFunc) {
		recordRoute(&docs, p, accessMarti, h)
		mux.HandleFunc(p, s.guard(accessMarti, h))
	}
	user := func(p string, h http.HandlerFunc) {
		recordRoute(&docs, p, accessUser, h)
		mux.HandleFunc(p, s.guard(accessUser, h))
	}
	full := func(p string, h http.HandlerFunc) {
		recordRoute(&docs, p, accessFull, h)
		mux.HandleFunc(p, s.guard(accessFull, h))
	}
	admin := func(p string, h http.HandlerFunc) {
		recordRoute(&docs, p, accessAdmin, h)
		mux.HandleFunc(p, s.guard(accessAdmin, h))
	}
	public := func(p string, h http.HandlerFunc) { recordRoute(&docs, p, accessAny, h); mux.HandleFunc(p, h) }

	public("GET /metrics", s.metricsHandler)
	public("GET /api/cluster/ws", s.apiClusterSocket)
	public("GET /api/cluster/blob/{hash}", s.apiClusterBlob)
	public("GET /Marti/api/version", s.martiVersion)
	public("GET /Marti/api/version/config", s.martiVersionConfig)
	public("GET /Marti/api/version/info", s.martiVersionInfo)
	public("GET /Marti/api/node/id", s.martiNodeID)
	public("GET /Marti/api/security/isSecure", s.martiIsSecure)
	marti("GET /Marti/api/util/user/roles", s.martiUserRoles)
	marti("GET /Marti/api/util/isAdmin", s.martiIsAdmin)
	marti("GET /Marti/api/clientEndPoints", s.martiClientEndpoints)
	marti("GET /Marti/api/contacts/all", s.martiContacts)
	marti("GET /Marti/api/contacts/all/full", s.martiContacts)
	marti("GET /Marti/api/contacts/all/lite", s.martiContacts)
	marti("GET /Marti/api/groups/all", s.martiGroupsAll)
	marti("GET /Marti/api/groups", s.martiGroupsAll)
	marti("GET /Marti/api/groups/groupCacheEnabled", s.martiGroupCache)
	marti("PUT /Marti/api/groups/active", s.martiGroupsActive)
	marti("PUT /Marti/api/groups/activebits", s.martiGroupsActiveBits)
	admin("PUT /Marti/api/groups/activeForce", s.martiGroupsActiveForce)
	admin("POST /Marti/api/groups/update", s.martiGroupsBulkUpdate)
	marti("GET /Marti/api/groups/update/{user}", s.martiGroupsUpdate)
	marti("GET /Marti/api/groups/user", s.martiGroupsAll)
	marti("GET /Marti/api/groups/{name}/{direction}", s.martiGroup)
	marti("GET /Marti/api/groupprefix", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.envelope("java.lang.String", ""))
	})
	marti("GET /Marti/api/subscriptions/all", s.martiSubscriptions)
	marti("GET /Marti/api/cot/xml/{uid}", s.martiCotXML)
	marti("GET /Marti/api/cot/xml/{uid}/all", s.martiCotXMLAll)
	marti("GET /Marti/api/cot/sa", s.martiCotSA)
	marti("GET /Marti/api/cot", s.martiCotByUIDs)
	marti("POST /Marti/api/cot", s.martiCotByUIDs)
	marti("GET /Marti/api/plugins/info/all", s.martiPluginInfo)
	marti("GET /Marti/api/plugins/info/all/started", s.martiPluginInfo)
	marti("GET /Marti/api/plugins/info/started", s.martiPluginInfo)
	marti("GET /Marti/api/plugins/info/enabled", s.martiPluginInfo)
	admin("POST /Marti/api/plugins/info/all/started", s.martiPluginToggle)
	admin("POST /Marti/api/plugins/info/started", s.martiPluginToggle)
	admin("POST /Marti/api/plugins/info/enabled", s.martiPluginToggle)
	admin("POST /Marti/api/plugins/info/archive", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.envelope("java.lang.Boolean", true))
	})
	mux.HandleFunc("/Marti/api/plugins/{name}/submit", s.martiPluginSubmit)
	mux.HandleFunc("PUT /Marti/api/plugins/{name}/submit/result", s.martiPluginSubmit)
	for _, m := range []string{"GET", "POST", "PUT", "DELETE"} {
		recordRoute(&docs, m+" /Marti/api/plugins/{name}/submit", accessUser, s.martiPluginSubmit)
	}
	recordRoute(&docs, "PUT /Marti/api/plugins/{name}/submit/result", accessUser, s.martiPluginSubmit)
	marti("GET /Marti/api/maplayers/all", s.martiMapLayersAll)
	marti("GET /Marti/api/maplayers/{uid}", s.martiMapLayerGet)
	marti("POST /Marti/api/maplayers", s.martiMapLayerSave)
	marti("PUT /Marti/api/maplayers", s.martiMapLayerSave)
	marti("DELETE /Marti/api/maplayers/{uid}", s.martiMapLayerDelete)
	marti("GET /Marti/api/certadmin/cert", s.martiCertAdmin)
	marti("GET /Marti/api/certadmin/cert/{a}", s.martiCertAdmin)
	marti("GET /Marti/api/certadmin/cert/{a}/{b}", s.martiCertAdmin)
	marti("DELETE /Marti/api/certadmin/cert/{a}", s.martiCertAdmin)
	marti("DELETE /Marti/api/certadmin/cert/{a}/{b}", s.martiCertAdmin)
	marti("GET /Marti/api/injectors/cot/uid", s.martiInjectors)
	marti("GET /Marti/api/injectors/cot/uid/{uid}", s.martiInjectors)
	marti("POST /Marti/api/injectors/cot/uid", s.martiInjectors)
	marti("PUT /Marti/api/injectors/cot/uid", s.martiInjectors)
	marti("DELETE /Marti/api/injectors/cot/uid", s.martiInjectors)
	marti("DELETE /Marti/api/injectors/cot/uid/{uid}", s.martiInjectors)
	marti("GET /Marti/api/files/metadata/count", s.filesCount)
	marti("GET /files/api/config", s.filesConfig)
	marti("GET /Marti/sync/{hash}/metadata", s.syncMetadata)
	marti("POST /Marti/ExportMissionKML", s.martiExportKML)
	marti("GET /Marti/api/repeater/list", s.martiRepeaterList)
	marti("GET /Marti/api/repeater/period", s.martiRepeaterPeriod)
	marti("POST /Marti/api/repeater/period", s.martiRepeaterPeriod)
	marti("GET /Marti/api/repeater/remove/{uid}", s.martiRepeaterRemove)
	marti("GET /Marti/api/security/config", s.martiSecurityConfig)
	marti("GET /Marti/api/authentication/config", s.martiAuthConfig)
	marti("GET /Marti/api/security/verifyConfig", s.martiVerifyConfig)
	marti("GET /Marti/api/pagedmissions", s.martiPagedMissions)
	marti("GET /Marti/api/user-management/api/{action}", s.martiUserManagement)
	marti("POST /Marti/api/user-management/api/{action}", s.martiUserManagement)
	marti("PUT /Marti/api/user-management/api/{action}", s.martiUserManagement)
	marti("GET /Marti/api/user-management/api/{action}/{arg}", s.martiUserManagement)
	marti("DELETE /Marti/api/user-management/api/{action}/{arg}", s.martiUserManagement)
	marti("GET /user-management/api/{action}", s.martiUserManagement)
	marti("POST /user-management/api/{action}", s.martiUserManagement)
	marti("PUT /user-management/api/{action}", s.martiUserManagement)
	marti("GET /user-management/api/{action}/{arg}", s.martiUserManagement)
	marti("DELETE /user-management/api/{action}/{arg}", s.martiUserManagement)
	admin("GET /Marti/api/config", s.martiCoreConfig)
	admin("GET /Marti/api/cachedConfig", s.martiCoreConfig)
	admin("GET /Marti/api/cachedInputConfig", s.martiCachedInputConfig)
	marti("PUT /Marti/api/video/{uid}", s.videoPut)
	marti("GET /Marti/api/datafeeds", s.martiDataFeeds)
	marti("GET /Marti/api/datafeeds/stats", s.martiDataFeedStats)
	marti("GET /Marti/api/datafeeds/stats/{uuid}", s.martiDataFeedStats)
	marti("GET /Marti/api/datafeeds/bounds/{bbox}", s.martiDataFeedsInBounds)
	marti("GET /Marti/api/datafeeds/bounds/polygon", s.martiDataFeedsInPolygon)
	marti("POST /Marti/api/datafeeds/bounds/polygon", s.martiDataFeedsInPolygon)
	admin("GET /Marti/api/inputs", s.martiInputs)
	admin("POST /Marti/api/inputs", s.martiInputSave)
	admin("GET /Marti/api/inputs/config", s.martiInputsConfig)
	admin("PUT /Marti/api/inputs/config", s.martiInputsConfig)
	admin("GET /Marti/api/inputs/{name}", s.martiInput)
	admin("PUT /Marti/api/inputs/{name}", s.martiInputSave)
	admin("DELETE /Marti/api/inputs/{name}", s.martiInputDelete)
	admin("POST /Marti/api/datafeeds", s.martiDataFeedCreate)
	marti("GET /Marti/api/datafeeds/{name}", s.martiDataFeedGet)
	admin("PUT /Marti/api/datafeeds/{name}", s.martiDataFeedModify)
	admin("DELETE /Marti/api/datafeeds/{name}", s.martiDataFeedDelete)
	admin("POST /Marti/api/datafeeds/predicate", s.martiPredicateFeedSave)
	admin("PUT /Marti/api/datafeeds/predicate", s.martiPredicateFeedSave)
	marti("GET /Marti/api/datafeeds/predicate/{uuid}", s.martiPredicateFeedGet)
	admin("DELETE /Marti/api/datafeeds/predicate/{uuid}", s.martiPredicateFeedDelete)
	marti("GET /Marti/api/datafeeds/{uuid}/{what}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("what") != "cots_types" {
			s.martiUnknown(w, r)
			return
		}
		s.martiDataFeedTypes(w, r)
	})
	marti("GET /Marti/api/datafeeds/{uuid}/cots/{type}", s.martiDataFeedCots)

	public("GET /Marti/api/tls/config", s.martiTLSConfig)
	user("POST /Marti/api/tls/signClient", s.martiSignClientV1)
	user("POST /Marti/api/tls/signClient/{$}", s.martiSignClientV1)
	user("POST /Marti/api/tls/signClient/v2", s.martiSignClientV2)
	full("GET /Marti/api/tls/makeClientKeyStore", s.martiMakeKeyStore)
	marti("GET /Marti/api/tls/profile/enrollment", s.martiEnrollmentProfile)
	mux.HandleFunc("/Marti/api/device/profile", s.guard(accessMarti, s.deviceProfileRouter))
	mux.HandleFunc("/Marti/api/device/profile/", s.guard(accessMarti, s.deviceProfileRouter))
	marti("GET /Marti/api/tls/profile/tool/{tool}/file", s.martiToolProfileFile)
	marti("GET /api/connection", s.martiConnectionProfile)

	marti("POST /Marti/ErrorLog", s.clientLogPost)
	admin("GET /Marti/ErrorLog", s.clientLogGet)
	admin("DELETE /Marti/ErrorLog", s.clientLogDelete)
	admin("GET /api/client-logs", s.clientLogGet)
	admin("GET /api/client-logs/{id}", s.clientLogGet)
	admin("DELETE /api/client-logs/{id}", s.clientLogDelete)

	marti("POST /Marti/sync/missionupload", s.martiMissionUpload)
	marti("PUT /Marti/sync/missionupload", s.martiMissionUpload)
	marti("GET /Marti/sync/missionquery", s.martiMissionQuery)
	marti("POST /Marti/sync/missionquery", formAsQuery(s.martiMissionQuery))
	marti("POST /Marti/sync/upload", s.martiSyncUpload)
	marti("PUT /Marti/sync/upload", s.martiSyncUpload)
	marti("GET /Marti/sync/content", s.martiSyncContent)
	marti("HEAD /Marti/sync/content", s.martiSyncContent)
	marti("PUT /Marti/sync/content", s.martiSyncContentPut)
	marti("POST /Marti/sync/content", s.martiSyncContentPut)
	marti("GET /Marti/sync/search", s.martiSyncSearch)
	marti("POST /Marti/sync/search", formAsQuery(s.martiSyncSearch))
	marti("DELETE /Marti/sync/delete", s.martiFileDelete)
	marti("GET /Marti/sync/delete", s.martiFileDelete)
	marti("POST /Marti/sync/delete", formAsQuery(s.martiFileDelete))
	marti("GET /Marti/GetTime", s.martiServerTime)
	marti("POST /Marti/GetTime", s.martiServerTime)
	marti("GET /Marti/GetCotData", s.martiGetCotData)
	marti("POST /Marti/GetCotData", s.martiGetCotData)
	marti("GET /Marti/api/sync/search", s.martiAPISyncSearch)
	marti("GET /Marti/api/sync/metadata/{hash}/tool", s.martiMetadataTool)
	marti("PUT /Marti/api/sync/metadata/{hash}/tool", s.martiMetadataTool)
	marti("PUT /Marti/api/sync/metadata/{hash}/keywords", s.martiMetadataKeywords)
	marti("PUT /Marti/api/sync/metadata/{hash}/expiration", s.martiMetadataExpiration)
	marti("GET /Marti/api/files/metadata", s.martiFilesMetadata)
	marti("GET /Marti/api/files/{hash}", s.martiFileGet)
	marti("PUT /Marti/api/files/{hash}/metadata", s.martiFilePutMetadata)
	marti("PUT /Marti/api/sync/metadata/{hash}/{metadata}", s.martiSetMetadata)
	marti("GET /Marti/api/resources/{hash}", s.martiResource)
	marti("GET /Marti/api/users/all", s.martiUsersAll)
	marti("GET /Marti/api/users/{id}", s.martiUserByConnection)
	marti("GET /Marti/api/home", s.martiHome)
	marti("GET /Marti/api/ver", s.martiVer)
	marti("GET /Marti/api/util/isLdapAdmin", s.martiIsLdapAdmin)
	admin("GET /Marti/api/groups/members", s.martiGroupMembers)
	marti("DELETE /Marti/api/files/{hash}", s.martiFileDelete)

	mux.HandleFunc("/Marti/api/missions", s.guard(accessMarti, s.missionRouter))
	mux.HandleFunc("/Marti/api/missions/", s.guard(accessMarti, s.missionRouter))

	marti("GET /Marti/vcm", s.vcmGet)
	marti("POST /Marti/vcm", s.vcmPost)
	marti("GET /Marti/api/video", s.videoList)
	marti("POST /Marti/api/video", s.videoPost)
	marti("GET /Marti/api/video/{uid}", s.videoGet)
	marti("DELETE /Marti/api/video/{uid}", s.videoDelete)

	marti("GET /Marti/ExportMissionKML", s.martiExportKML)
	marti("GET /Marti/TracksKML", s.martiExportKML)
	marti("POST /Marti/TracksKML", s.martiExportKML)

	s.excheckRoutes(marti)
	s.citrapRoutes(marti)
	s.takAdminRoutes(marti, admin)
	s.retentionRoutes(admin)
	s.qosRoutes(admin)
	s.iconRoutes(marti, admin)
	s.signalXMPPRoutes(marti)
	s.legacyServletRoutes(marti, admin)
	s.secConfigRoutes(marti, admin, public)
	s.ldapMgmtRoutes(admin)
	s.federationAPIRoutes(admin)
	public("GET /Marti/api/cadownload", s.fedCADownload)
	public("GET /takproto/1", s.serveTakProtoWebSocket)
	admin("POST /Marti/api/generateFederationJwtToken", s.martiGenerateFedToken)
	admin("POST /Marti/api/generateAndSaveFederationJwtToken", s.martiGenerateAndSaveFedToken)

	public("GET /api/packages", s.packagesList)
	public("GET /api/packages/product.infz", s.packagesProductInfz)
	public("HEAD /api/packages/product.infz", s.packagesProductInfz)
	public("GET /api/packages/product.inf", s.packagesProductInf)
	public("GET /api/packages/repositories.inf", s.packagesRepositories)
	public("GET /api/packages/{file}", s.packagesFile)
	public("GET /api/packages/{atak}/product.infz", s.packagesProductInfz)
	public("HEAD /api/packages/{atak}/product.infz", s.packagesProductInfz)
	public("GET /api/packages/{atak}/product.inf", s.packagesProductInf)
	public("GET /api/packages/{atak}/{file}", s.packagesFile)

	public("POST /api/login", s.apiLogin)
	public("POST /oauth/token", s.oauthToken)
	public("GET /login", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/", http.StatusFound) })
	public("POST /login", s.formLogin)
	public("GET /login/auth", s.loginAuth)
	public("GET /login/redirect", s.loginRedirect)
	public("GET /login/refresh", s.loginRefresh)
	public("GET /login/authserver", s.loginAuthServer)
	public("GET /login/.well-known/openid-configuration", s.loginOpenIDConfig)
	public("GET /logout", s.loginLogout)
	public("POST /logout", s.loginLogout)
	user("GET /token/access", s.tokenAccess)
	user("GET /token/callsign", s.tokenCallsign)
	admin("GET /Marti/api/token", s.martiTokens)
	admin("DELETE /Marti/api/token/{token}", s.martiTokenRevoke)
	admin("DELETE /Marti/api/token/revoke/{tokens}", s.martiTokenRevoke)
	public("GET /.well-known/acme-challenge/{token}", s.acmeChallenge)
	admin("GET /api/letsencrypt", s.apiACME)
	admin("GET /api/telegram", s.apiTelegram)
	admin("GET /api/jobs", s.apiJobs)
	admin("POST /api/jobs/{id}/{action}", s.apiJobAction)
	admin("POST /api/telegram", s.apiTelegram)
	admin("POST /api/letsencrypt", s.apiACME)
	public("POST /api/login/verify", s.apiLoginVerify)
	public("GET /api/auth/options", s.apiAuthOptions)
	public("POST /api/password/forgot", s.apiPasswordForgot)
	public("POST /api/password/reset", s.apiPasswordReset)
	public("POST /api/register", s.apiRegister)
	public("POST /api/register/verify", s.apiRegisterVerify)
	user("GET /api/account", s.apiAccount)
	full("PUT /api/account/email", s.apiAccountEmail)
	full("POST /api/account/2fa/totp", s.apiTOTPSetup)
	full("POST /api/account/2fa/enable", s.apiTwoFactorEnable)
	full("DELETE /api/account/2fa", s.apiTwoFactorDisable)
	admin("DELETE /api/users/{name}/2fa", s.apiUserReset2FA)
	admin("POST /api/users/{name}/approve", s.apiUserApprove)
	admin("POST /api/settings/email/test", s.apiEmailTest)
	public("GET /locate", s.locatePage)
	public("POST /locate/api", s.locatePost)
	public("POST /api/logout", s.apiLogout)
	public("GET /api/ca.pem", s.apiCA)
	public("GET /api/truststore.p12", s.apiTrustStore)
	public("GET /dl/{token}", s.downloadByLink)
	user("GET /api/me", s.apiMe)
	full("PUT /api/me/password", s.apiMePassword)
	user("GET /api/status", s.apiStatus)
	user("GET /api/connect", s.apiConnect)
	full("POST /api/connect/enroll", s.apiEnrollToken)
	user("GET /api/qr", s.apiQR)
	marti("GET /api/package", s.apiPackage)
	full("POST /api/package/link", s.apiPackageLink)
	user("GET /api/clients", s.apiClients)
	admin("DELETE /api/clients/{id}", s.apiKick)
	user("GET /api/devices", s.apiDevices)
	admin("DELETE /api/devices/{uid}", s.apiDeviceDelete)
	user("GET /api/cot/latest", s.apiLatest)
	user("GET /api/cot/history", s.apiHistory)
	user("POST /api/cot", s.apiPostCoT)
	user("DELETE /api/cot/{uid}", s.apiDeleteEvent)
	user("GET /api/cot/{uid}/image", s.apiEventImage)
	user("GET /api/tracks", s.apiTracks)
	user("GET /api/declination", s.apiDeclination)
	user("GET /api/goto", s.apiGoTo)
	user("GET /api/iconsets", s.apiIconsets)
	user("GET /api/kml", s.apiKML)
	user("GET /api/stream", s.apiStream)
	user("GET /api/calls", s.apiCallsInfo)
	user("GET /api/calls/ws", s.apiCallsSocket)
	user("POST /api/chat", s.apiChat)
	user("POST /api/markers", s.apiMarker)
	user("POST /api/drawings", s.apiDrawing)
	user("GET /api/emergencies", s.apiEmergencies)
	admin("GET /api/repeated", s.apiRepeatedList)
	admin("GET /api/datafeeds", s.apiDataFeeds)
	user("GET /api/voice", s.apiVoice)
	admin("DELETE /api/voice/users/{session}", s.apiVoiceKick)
	user("GET /api/video/streams", s.apiStreams)
	user("GET /api/video/recordings", s.apiRecordings)
	user("GET /api/video/recordings/{rest...}", s.apiRecordingFile)
	admin("DELETE /api/video/recordings/{rest...}", s.apiRecordingFile)
	admin("POST /api/video-record/{rest...}", s.apiRecordControl)
	admin("DELETE /api/video-record/{rest...}", s.apiRecordControl)
	user("GET /api/video/live/{rest...}", s.apiLiveStream)
	admin("DELETE /api/video/streams/{rest...}", s.apiStreamStop)
	admin("POST /api/repeated/{uid}", s.apiRepeatedAdd)
	admin("DELETE /api/repeated/{uid}", s.apiRepeatedDelete)
	admin("GET /api/logs", s.apiLogs)
	admin("GET /api/logs/stream", s.apiLogStream)
	admin("GET /api/users", s.apiUsers)
	admin("POST /api/users", s.apiUserCreate)
	admin("GET /api/users/{name}", s.apiUserGet)
	admin("PUT /api/users/{name}", s.apiUserUpdate)
	admin("DELETE /api/users/{name}", s.apiUserDelete)
	admin("POST /api/users/{name}/revoke", s.apiUserRevoke)
	admin("POST /api/certs/{serial}/revoke", s.apiCertRevoke)
	admin("GET /api/certs/revocation", s.apiRevocationStatus)
	admin("GET /api/metrics/cloudwatch", s.apiCloudWatchStatus)
	s.fedHubRoutes(admin)
	admin("POST /api/certs/server/renew", s.apiRenewServerCert)
	user("GET /api/groups", s.apiGroups)
	admin("POST /api/groups", s.apiGroupCreate)
	admin("DELETE /api/groups/{name}", s.apiGroupDelete)
	user("GET /api/tokens", s.apiTokens)
	full("POST /api/tokens", s.apiTokenCreate)
	user("DELETE /api/tokens/{id}", s.apiTokenDelete)
	user("GET /api/files", s.apiFiles)
	user("POST /api/files", s.apiFileUpload)
	user("PUT /api/files/{uid}", s.apiFileUpdate)
	user("DELETE /api/files/{uid}", s.martiFileDeleteByUID)
	user("POST /api/files/{uid}/share", s.apiFileShare)
	user("GET /api/files/{uid}/download", s.apiFileDownload)
	user("GET /api/missions", s.apiMissions)
	user("POST /api/missions", s.apiMissionCreate)
	user("GET /api/missions/{name}", s.apiMissionGet)
	user("DELETE /api/missions/{name}", s.apiMissionDelete)
	user("GET /api/video", s.apiVideos)
	user("POST /api/video", s.apiVideoCreate)
	user("DELETE /api/video/{uid}", s.apiVideoDelete)
	user("POST /api/video/{uid}/share", s.apiVideoShare)
	admin("GET /api/profiles", s.apiProfiles)
	admin("POST /api/profiles", s.apiProfileCreate)
	admin("DELETE /api/profiles/{id}", s.apiProfileDelete)
	admin("GET /api/plugins", s.apiPlugins)
	admin("POST /api/plugins", s.apiPluginUpload)
	admin("DELETE /api/plugins/{id}", s.apiPluginDelete)
	admin("GET /api/settings", s.apiSettings)
	admin("PUT /api/settings", s.apiSettingsUpdate)
	admin("PATCH /api/settings", s.apiSettingsChange)
	admin("POST /api/restart", s.apiRestart)
	admin("GET /api/cluster", s.apiClusterStatus)
	admin("POST /api/cluster/invite", s.apiClusterInvite)
	admin("POST /api/cluster/join", s.apiClusterJoin)
	admin("POST /api/cluster/leave", s.apiClusterLeave)
	admin("GET /api/update", s.apiUpdateStatus)
	admin("POST /api/update/check", s.apiUpdateStatus)
	admin("POST /api/update/install", s.apiUpdateInstall)
	admin("GET /api/backup", s.apiBackup)
	admin(
		"GET /api/peers",
		func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, s.peerStatus()) },
	)
	admin(
		"GET /api/federation",
		func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, s.federationStatus()) },
	)
	admin(
		"GET /api/feeds",
		func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, s.feedStatus()) },
	)
	admin("POST /api/ldap/test", s.apiLDAPTest)
	admin("GET /api/performance", s.apiPerformance)
	admin("GET /api/server-plugins", s.apiServerPluginsList)
	admin("POST /api/links/invite", s.apiLinkInvite)
	admin("POST /api/links/join", s.apiLinkJoin)
	admin("GET /api/server-plugins/{name}/logs", s.apiServerPluginLogs)
	admin("POST /api/server-plugins/{name}/{action}", s.apiServerPluginAction)
	admin("PUT /api/server-plugins/{name}", s.apiServerPluginPut)
	admin("PUT /api/server-plugins/{name}/settings", s.apiServerPluginSettings)
	user("GET /api/plugin-pages", s.apiPluginPages)
	user("GET /api/plugins/intercept", s.apiPluginIntercept)
	public("/plugins/{name}/{rest...}", s.pluginProxy)
	admin("DELETE /api/server-plugins/{name}", s.apiServerPluginDelete)
	admin(
		"GET /api/meshtastic",
		func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, s.meshStatus()) },
	)

	mux.HandleFunc("/Marti/", s.martiUnknown)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(
			w,
			http.StatusNotFound,
			map[string]string{"error": "unknown API endpoint " + r.Method + " " + r.URL.Path},
		)
	})
	assets := http.FileServerFS(web.Assets())
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", noCache(assets)))
	mux.HandleFunc("GET /{$}", s.dashboardIndex)
	mux.HandleFunc("/", s.webContent)
	mux.HandleFunc(
		"GET /favicon.ico",
		func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) },
	)
	user("GET /v3/api-docs", s.apiOpenAPIJSON)
	user("GET /v3/api-docs.yaml", s.apiOpenAPIYAML)
	user("GET /swagger-ui/index.html", s.apiExplorer)
	user("GET /swagger-ui.html", s.apiExplorer)
	docs = append(docs, subRouteDocs()...)
	s.apiRoutes.Store(&docs)
	return mux
}

func formAsQuery(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := r.ParseForm(); err == nil {
			r.URL.RawQuery = r.Form.Encode()
		}
		h(w, r)
	}
}

func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		if strings.HasSuffix(r.URL.Path, ".woff2") {
			w.Header().Set("Content-Type", "font/woff2")
		}
		h.ServeHTTP(w, r)
	})
}

func (s *Server) dashboardIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().
		Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob: https: http:; media-src 'self' blob:; connect-src 'self' ws: wss:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
	w.Write(web.Index())
}

func (s *Server) martiUnknown(w http.ResponseWriter, r *http.Request) {
	s.log.Debug(
		"unhandled Marti request",
		"method",
		r.Method,
		"path",
		r.URL.Path,
		"query",
		r.URL.RawQuery,
		"agent",
		r.UserAgent(),
	)
	writeJSON(w, http.StatusNotFound, s.envelope("error", "not implemented: "+r.Method+" "+r.URL.Path))
}

func (s *Server) apiPortRoutes(mux *http.ServeMux) http.Handler {
	fts := s.ftsRoutes()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h, pattern := fts.Handler(r); pattern != "" {
			h.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func pathSegments(r *http.Request, prefix string) []string {
	p := strings.TrimPrefix(r.URL.EscapedPath(), prefix)
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	parts := strings.Split(p, "/")
	for i, s := range parts {
		if v, err := url.PathUnescape(s); err == nil {
			parts[i] = v
		}
	}
	return parts
}

func isRead(method string) bool { return method == http.MethodGet || method == http.MethodHead }

// missionPathOnlyWrites reports whether a path below a mission has nothing to show and only takes changes.
func missionPathOnlyWrites(seg []string) bool {
	if len(seg) == 0 {
		return false
	}
	switch seg[0] {
	case "password", "expiration", "invite", "externaldata":
		return true
	case "parent":
		return len(seg) > 1
	}
	return false
}

func (s *Server) missionRouter(w http.ResponseWriter, r *http.Request) {
	seg := pathSegments(r, "/Marti/api/missions")
	method := r.Method
	notFound := func() {
		s.martiUnknown(w, r)
	}
	if len(seg) == 0 {
		switch method {
		case http.MethodGet:
			s.missionList(w, r)
		case http.MethodDelete:
			s.missionDeleteByQuery(w, r)
		default:
			notFound()
		}
		return
	}
	switch {
	case len(seg) == 1 && seg[0] == "invitations" && method == http.MethodGet:
		s.missionInvitations(w, r)
		return
	case len(seg) == 3 && seg[0] == "all" && seg[1] == "subscriptions" && seg[2] == "guid":
		s.missionAllSubscriptionsGUID(w, r)
		return
	case len(seg) == 2 && seg[0] == "all":
		switch seg[1] {
		case "invitations":
			s.missionInvitations(w, r)
		case "subscriptions":
			s.missionAllSubscriptions(w, r)
		case "logs":
			s.missionAllLogs(w, r)
		default:
			notFound()
		}
		return
	case len(seg) >= 2 && seg[0] == "logs" && seg[1] == "entries":
		if len(seg) == 2 && (method == http.MethodPost || method == http.MethodPut) {
			s.missionLogCreate(w, r)
			return
		}
		if len(seg) == 3 {
			r.SetPathValue("id", seg[2])
			switch method {
			case http.MethodGet:
				s.missionLogGet(w, r)
				return
			case http.MethodDelete:
				s.missionLogDelete(w, r)
				return
			}
		}
		notFound()
		return
	case len(seg) == 1 && seg[0] == "exchecktemplates", len(seg) == 1 && seg[0] == "ExCheckTemplates":
		s.excheckTemplateMission(w, r)
		return
	}
	if seg[0] == "guid" {
		if len(seg) < 2 {
			notFound()
			return
		}
		r.SetPathValue("guid", seg[1])
		if mm, ok := s.missions.ByGUID(seg[1]); ok {
			r.SetPathValue("name", mm.Name)
		}
		seg = seg[2:]
	} else {
		r.SetPathValue("name", seg[0])
		seg = seg[1:]
	}
	action := ""
	if len(seg) > 0 {
		action = seg[0]
	}
	if isRead(method) && missionPathOnlyWrites(seg) {
		notFound()
		return
	}
	switch action {
	case "":
		switch method {
		case http.MethodGet:
			s.missionGet(w, r)
		case http.MethodPut, http.MethodPost:
			if r.PathValue("guid") != "" {
				notFound()
				return
			}
			s.missionCreate(w, r)
		case http.MethodDelete:
			s.missionDelete(w, r)
		default:
			notFound()
		}
	case "subscription":
		if method == http.MethodPost {
			body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
			if t := bytes.TrimSpace(body); len(t) > 0 && t[0] == '[' {
				s.missionSetSubscriptionRoles(w, r, t)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		switch method {
		case http.MethodPut, http.MethodPost:
			s.missionSubscribe(w, r)
		case http.MethodGet:
			s.missionSubscription(w, r)
		case http.MethodDelete:
			s.missionUnsubscribe(w, r)
		default:
			notFound()
		}
	case "subscriptions":
		if len(seg) == 2 && seg[1] == "roles" {
			s.missionRoles(w, r)
			return
		}
		s.missionSubscriptions(w, r)
	case "role":
		if method == http.MethodPut {
			s.missionSetRole(w, r)
		} else {
			s.missionMyRole(w, r)
		}
	case "contents":
		switch {
		case len(seg) == 2 && seg[1] == "missionpackage" && (method == http.MethodPut || method == http.MethodPost):
			s.missionContentsPackage(w, r)
		case method == http.MethodPut || method == http.MethodPost:
			s.missionContentsAdd(w, r)
		case method == http.MethodDelete:
			s.missionContentsRemove(w, r)
		case method == http.MethodGet:
			s.missionContentsList(w, r)
		default:
			notFound()
		}
	case "changes":
		s.missionChanges(w, r)
	case "cot":
		s.missionCoT(w, r)
	case "log":
		s.missionLogs(w, r)
	case "kml":
		s.missionKML(w, r)
	case "archive":
		s.missionArchiveGet(w, r)
	case "keywords":
		if len(seg) == 2 {
			r.SetPathValue("keyword", seg[1])
		}
		if isRead(method) {
			s.missionKeywordList(w, r)
			return
		}
		s.missionKeywords(w, r)
	case "password":
		s.missionPassword(w, r)
	case "expiration":
		s.missionExpiration(w, r)
	case "invite":
		if len(seg) == 3 {
			r.SetPathValue("type", seg[1])
			r.SetPathValue("invitee", seg[2])
			if method == http.MethodDelete {
				s.missionUninvite(w, r)
			} else {
				s.missionInvite(w, r)
			}
			return
		}
		if method == http.MethodPost {
			s.missionInvite(w, r)
			return
		}
		notFound()
	case "invitations":
		s.missionInvitations(w, r)
	case "contacts":
		s.missionContacts(w, r)
	case "parent":
		if len(seg) == 3 && seg[1] == "guid" && method == http.MethodPut {
			r.SetPathValue("parent", seg[2])
			if p, ok := s.missions.ByGUID(seg[2]); ok {
				r.SetPathValue("parent", p.Name)
			}
			s.missionSetParent(w, r)
			return
		}
		if len(seg) == 2 {
			r.SetPathValue("parent", seg[1])
			s.missionSetParent(w, r)
			return
		}
		if method == http.MethodDelete {
			s.missionSetParent(w, r)
			return
		}
		s.missionParent(w, r)
	case "children":
		s.missionChildren(w, r)
	case "externaldata":
		if len(seg) >= 2 {
			r.SetPathValue("id", seg[1])
		}
		if len(seg) == 3 && seg[2] == "change" && method == http.MethodPost {
			s.missionExternalDataChanged(w, r)
			return
		}
		if len(seg) > 2 {
			notFound()
			return
		}
		s.missionExternalData(w, r)
	case "feed", "feeds":
		switch {
		case len(seg) == 1 && (method == http.MethodPost || method == http.MethodPut):
			s.missionFeedAdd(w, r)
		case len(seg) == 2 && method == http.MethodDelete:
			r.SetPathValue("uid", seg[1])
			s.missionFeedDelete(w, r)
		case len(seg) == 1 && method == http.MethodGet:
			if mm, ok := s.loadMissionAny(w, r); ok {
				out := []map[string]any{}
				for _, f := range mm.Feeds {
					out = append(out, s.missionFeedJSON(f))
				}
				writeJSON(w, http.StatusOK, s.envelope("MissionFeed", out))
			}
		default:
			notFound()
		}
	case "maplayers":
		switch {
		case len(seg) == 1 && (method == http.MethodPost || method == http.MethodPut):
			s.missionMapLayerSave(w, r)
		case len(seg) == 2 && method == http.MethodDelete:
			r.SetPathValue("uid", seg[1])
			s.missionMapLayerDelete(w, r)
		case len(seg) == 1 && method == http.MethodGet:
			if mm, ok := s.loadMissionAny(w, r); ok {
				layers := mm.MapLayers
				if layers == nil {
					layers = []MapLayer{}
				}
				writeJSON(w, http.StatusOK, s.envelope("MapLayer", layers))
			}
		default:
			notFound()
		}
	case "properties":
		key := ""
		if len(seg) == 2 {
			key = seg[1]
		}
		s.missionProperties(w, r, key)
	case "layers":
		s.missionLayers(w, r, seg[1:])
	case "copy":
		if method == http.MethodPut || method == http.MethodPost {
			s.missionCopy(w, r)
		} else {
			notFound()
		}
	case "send":
		if method == http.MethodPost || method == http.MethodPut {
			s.missionSend(w, r)
		} else {
			notFound()
		}
	case "token":
		s.missionAccessToken(w, r)
	case "content", "uid":
		if len(seg) == 3 && seg[2] == "keywords" && (method == http.MethodPut || method == http.MethodDelete) {
			s.missionItemKeywords(w, r, action, seg[1])
			return
		}
		notFound()
	default:
		notFound()
	}
}
