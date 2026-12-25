package server

import (
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"
)

// settingSecret is a setting that is never sent back once saved, with the addresses of the server that receives it.
type settingSecret struct {
	name      string
	value     *string
	addresses []string
}

// secretSettings lists the passwords, keys and tokens in the settings, named so a saved value can be found again.
func secretSettings(c *Config) []settingSecret {
	oauth := []string{c.OAuth.Issuer, c.OAuth.DiscoveryURL, c.OAuth.TokenEndpoint}
	list := []settingSecret{
		{"ldap", &c.LDAP.BindPassword, []string{c.LDAP.URL}},
		{"email", &c.Email.Password, []string{c.Email.Host}},
		{"adsb", &c.Feeds.ADSB.APIKey, []string{c.Feeds.ADSB.URL}},
		{"telegram", &c.Telegram.Token, []string{c.Telegram.APIURL}},
		{"metrics", &c.Metrics.Token, nil},
		{"cloudwatch", &c.Metrics.CloudWatch.SecretAccessKey, []string{c.Metrics.CloudWatch.Endpoint}},
		{"external ca", &c.Certificates.External.Password, []string{c.Certificates.External.URL}},
		{"oauth", &c.OAuth.ClientSecret, oauth},
		{"cluster", &c.Cluster.Secret, nil},
	}
	for i := range c.Peers {
		p := &c.Peers[i]
		list = append(list,
			settingSecret{"link password " + p.Name, &p.Password, []string{p.URL}},
			settingSecret{"link certificate " + p.Name, &p.CertPass, nil},
			settingSecret{"link token " + p.Name, &p.Token, []string{p.URL}},
		)
	}
	for i := range c.DataFeeds {
		f := &c.DataFeeds[i]
		list = append(list, settingSecret{"data feed " + f.UUID, &f.Password, []string{f.URL, f.Address}})
	}
	for i := range c.Email.Whitelist {
		line := &c.Email.Whitelist[i]
		groups := strings.Join(append([]string{line.Group}, line.Groups...), ",")
		list = append(list, settingSecret{"registration " + line.Domain + " " + groups, &line.Token, nil})
	}
	for i := range c.Meshtastic.Channels {
		ch := &c.Meshtastic.Channels[i]
		if !isPublicChannelKey(ch.Key) {
			list = append(list, settingSecret{"mesh channel " + ch.Name, &ch.Key, nil})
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

// sameServer reports whether a secret still goes to a server it was entered for.
func sameServer(before, after settingSecret) bool {
	for i, address := range after.addresses {
		if address != "" && maskAddress(address) != maskAddress(before.addresses[i]) {
			return false
		}
	}
	return true
}

// restoreSecrets puts the saved values back where the caller sent the mask, but never for a server they were not entered for.
func restoreSecrets(c, saved *Config) error {
	before := map[string][]settingSecret{}
	for _, secret := range secretSettings(saved) {
		before[secret.name] = append(before[secret.name], secret)
	}
	for _, secret := range secretSettings(c) {
		same := before[secret.name]
		if len(same) > 1 {
			before[secret.name] = same[1:]
		}
		if *secret.value != secretMask {
			continue
		}
		*secret.value = ""
		if len(same) == 0 {
			continue
		}
		if !sameServer(same[0], secret) {
			return fmt.Errorf("the address for %s changed, so enter its password, key or token again", secret.name)
		}
		*secret.value = *same[0].value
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

// applySettings changes the settings the caller sent and leaves the others as they are.
func applySettings(c *Config, body []byte) error {
	hideSecrets(c)
	if err := jsonUnmarshalStrict(body, c); err != nil {
		return err
	}
	var sent Config
	if err := jsonUnmarshalStrict(body, &sent); err != nil {
		return err
	}
	takeSentLists(reflect.ValueOf(c).Elem(), reflect.ValueOf(&sent).Elem())
	return nil
}

// takeSentLists replaces every list the caller sent, because decoding over a saved list leaves parts of its old entries.
func takeSentLists(c, sent reflect.Value) {
	for i := range sent.NumField() {
		to, from := c.Field(i), sent.Field(i)
		switch from.Kind() {
		case reflect.Struct:
			takeSentLists(to, from)
		case reflect.Slice:
			if to.CanSet() && !from.IsNil() {
				to.Set(from)
			}
		}
	}
}
