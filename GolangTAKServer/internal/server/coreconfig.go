package server

import "net/http"

// takInputs returns every listening input in TAK Server's Input shape.
func (s *Server) takInputs() []any {
	out := []any{}
	for _, m := range s.inputMetrics(false) {
		if in, ok := m["input"]; ok {
			out = append(out, in)
		}
	}
	return out
}

// takCoreConfig describes the running settings in TAK Server's CoreConfig shape, without passwords or keys.
func (s *Server) takCoreConfig() map[string]any {
	cfg := s.Config()
	p := cfg.Ports
	var connectors []any
	add := func(name string, port int, clientAuth bool) {
		if port > 0 {
			connectors = append(
				connectors,
				map[string]any{"name": name, "port": port, "tls": true, "clientAuth": clientAuth,
					"allowBasicAuth": true, "enableAdminUI": true, "enableWebtak": true, "enableNonAdminUI": true},
			)
		}
	}
	add("https", p.HTTPS, true)
	add("cert_https", p.Enroll, false)
	fed := s.fedConfigJSON()
	authDefault := "file"
	auth := map[string]any{
		"x509Groups":          true,
		"x509AddAnonymous":    cfg.AllowAnonymous,
		"x509CheckRevocation": len(cfg.Certificates.Revocation.CRLFiles) > 0 || cfg.Certificates.Revocation.OCSP,
	}
	if cfg.LDAP.Enabled {
		authDefault = "ldap"
		auth["ldap"] = s.ldapConfigJSON(cfg.LDAP)
	}
	auth["default"] = authDefault
	return map[string]any{
		"network": map[string]any{
			"input": s.takInputs(), "connector": connectors, "serverId": cfg.NodeID, "takServerHost": cfg.Address,
			"missionDeleteRequiresOwner": cfg.MissionPolicy.DeleteRequiresOwner, "missionCreateGroupsRegex": cfg.MissionPolicy.CreateGroupsRegex, "version": "GolangTAKServer " + s.Version,
		},
		"auth": auth,
		"federation": map[string]any{
			"enableFederation": cfg.Federation.Enabled, "allowMissionFederation": fed["allowMissionFederation"],
			"allowDataFeedFederation": fed["allowDataFeedFederation"], "allowFederatedDelete": fed["allowFederatedDelete"],
			"enableMissionFederationDisruptionTolerance":         fed["enableMissionFederationDisruptionTolerance"],
			"missionFederationDisruptionToleranceRecencySeconds": fed["missionFederationDisruptionToleranceRecencySeconds"],
			"enableDataPackageAndMissionFileFilter":              fed["enableDataPackageAndMissionFileFilter"],
			"federationServer": map[string]any{
				"port":       p.Federation,
				"v1Enabled":  cfg.Federation.Enabled && p.Federation > 0,
				"v2Port":     p.FederationV2,
				"v2Enabled":  cfg.Federation.Enabled && p.FederationV2 > 0,
				"httpsPort":  cfg.FederationHTTPSPort(),
				"webBaseUrl": fed["webBaseURL"],
			},
		},
		"certificateSigning": map[string]any{
			"ca": "TAKServer",
			"takserverCAConfig": map[string]any{
				"validityDays": cfg.Certificates.ClientDays,
				"signatureAlg": "SHA256WithRSA",
			},
		},
		"security": map[string]any{
			"tls": map[string]any{
				"context":        "TLSv1.2",
				"keystore":       "PEM",
				"keystoreFile":   "certs/server.pem",
				"truststore":     "PEM",
				"truststoreFile": "certs/ca.pem",
				"enableOCSP":     cfg.Certificates.Revocation.OCSP,
				"responderUrl":   cfg.Certificates.Revocation.OCSPResponder,
			},
		},
		"repeater": map[string]any{
			"enable":       cfg.Repeater.Enabled,
			"periodMillis": cfg.Repeater.IntervalSec * 1000,
		},
		"vbm": map[string]any{
			"enabled":               cfg.VBM.Enabled,
			"disableSASharing":      cfg.VBM.SADisabled,
			"disableChatSharing":    cfg.VBM.ChatDisabled,
			"networkClassification": cfg.VBM.NetworkClassification,
		},
		"locate": map[string]any{
			"enabled":      cfg.Locate.Enabled,
			"requireLogin": !cfg.Locate.Public,
			"cotType":      cfg.Locate.CotType,
			"group":        cfg.Locate.Group,
			"mission":      cfg.Locate.Mission,
		},
		"cluster": map[string]any{"enabled": cfg.Cluster.Enabled},
	}
}

func (s *Server) martiCoreConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.takCoreConfig())
}

func (s *Server) martiCachedInputConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.takInputs())
}
