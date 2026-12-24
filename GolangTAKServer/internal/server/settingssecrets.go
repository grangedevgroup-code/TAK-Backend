package server

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// settingSecret is a setting that is never sent back once saved.
type settingSecret struct {
	name  string
	value *string
}

// secretSettings lists the passwords, keys and tokens in the settings, named so a saved value can be found again.
func secretSettings(c *Config) []settingSecret {
	list := []settingSecret{
		{"ldap", &c.LDAP.BindPassword},
		{"email", &c.Email.Password},
		{"adsb", &c.Feeds.ADSB.APIKey},
		{"telegram", &c.Telegram.Token},
		{"metrics", &c.Metrics.Token},
		{"cloudwatch", &c.Metrics.CloudWatch.SecretAccessKey},
		{"external ca", &c.Certificates.External.Password},
		{"oauth", &c.OAuth.ClientSecret},
		{"cluster", &c.Cluster.Secret},
	}
	for i := range c.Peers {
		p := &c.Peers[i]
		list = append(list,
			settingSecret{"link password " + p.Name, &p.Password},
			settingSecret{"link certificate " + p.Name, &p.CertPass},
			settingSecret{"link token " + p.Name, &p.Token},
		)
	}
	for i := range c.DataFeeds {
		list = append(list, settingSecret{"data feed " + c.DataFeeds[i].UUID, &c.DataFeeds[i].Password})
	}
	for i := range c.Email.Whitelist {
		line := &c.Email.Whitelist[i]
		groups := strings.Join(append([]string{line.Group}, line.Groups...), ",")
		list = append(list, settingSecret{"registration " + line.Domain + " " + groups, &line.Token})
	}
	for i := range c.Meshtastic.Channels {
		ch := &c.Meshtastic.Channels[i]
		if !isPublicChannelKey(ch.Key) {
			list = append(list, settingSecret{"mesh channel " + ch.Name, &ch.Key})
		}
	}
	return list
}

// isPublicChannelKey reports whether a mesh key is one of the short default keys every device knows.
func isPublicChannelKey(key string) bool {
	const longestPublicKey = len("AQ==")
	return len(key) <= longestPublicKey
}

// addressSettings lists the addresses that may carry a user name and password.
func addressSettings(c *Config) []*string {
	list := []*string{&c.Meshtastic.Upstream}
	for i := range c.Video.Sources {
		list = append(list, &c.Video.Sources[i].URL)
	}
	for i := range c.Peers {
		list = append(list, &c.Peers[i].URL)
	}
	return list
}

// maskAddress hides the password inside an address.
func maskAddress(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	if _, has := u.User.Password(); !has {
		return raw
	}
	u.User = url.UserPassword(u.User.Username(), secretMask)
	return strings.Replace(u.String(), url.QueryEscape(secretMask), secretMask, 1)
}

func hasMaskedPassword(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return false
	}
	password, _ := u.User.Password()
	return password == secretMask
}

// cloneConfig copies the settings so that changing the copy leaves the original alone.
func cloneConfig(c Config) (Config, error) {
	var out Config
	data, err := json.Marshal(c) // #nosec G117 -- copied in memory, never sent
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	return out, err
}

func hideSecrets(c *Config) {
	for _, secret := range secretSettings(c) {
		if *secret.value != "" {
			*secret.value = secretMask
		}
	}
	for _, address := range addressSettings(c) {
		*address = maskAddress(*address)
	}
}

// restoreSecrets puts the saved values back where the caller sent the mask.
func restoreSecrets(c, saved *Config) error {
	values := map[string]string{}
	for _, secret := range secretSettings(saved) {
		values[secret.name] = *secret.value
	}
	for _, secret := range secretSettings(c) {
		if *secret.value == secretMask {
			*secret.value = values[secret.name]
		}
	}
	addresses := map[string]string{}
	for _, address := range addressSettings(saved) {
		addresses[maskAddress(*address)] = *address
	}
	for _, address := range addressSettings(c) {
		if !hasMaskedPassword(*address) {
			continue
		}
		old, ok := addresses[maskAddress(*address)]
		if !ok {
			return fmt.Errorf("the address %s changed, so enter its password again", *address)
		}
		*address = old
	}
	return nil
}
