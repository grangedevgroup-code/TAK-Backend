package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestServerMapLayers(t *testing.T) {
	s := newTestServer(t, nil)
	member := addMember(t, s, "blair", "Blue")
	const layers = "/Marti/api/maplayers"
	runCalls(t, s, member, []apiCall{
		{"GET", layers + "/all", "", 200, `"data":[]`},
		{"POST", layers, `{"name":"Mine","url":"https://tiles.example/{z}"}`, 403, "only administrators"},
		{"DELETE", layers + "/one", "", 403, "only administrators"},
	})
	runCalls(t, s, adminHeaders(t, s), []apiCall{
		{"POST", layers, `{"uid":"one","name":"Topo","url":"https://tiles.example/{z}","defaultLayer":true}`, 200, `"type":"MapTile"`},
		{"POST", layers, `{"uid":"one","name":"Topo","url":"https://tiles.example/{z}"}`, 409, "already exists"},
		{"POST", layers, `{"uid":"two","name":"Air","type":"WMS","url":"https://air.example/wms","defaultLayer":true}`, 200, `"defaultLayer":true`},
		{"GET", layers + "/one", "", 200, `"defaultLayer":false`},
		{"PUT", layers, `{"uid":"one","name":"Topo 2","url":"https://tiles.example/{z}"}`, 200, "Topo 2"},
		{"PUT", layers, `{"uid":"none","name":"Topo","url":"https://tiles.example/{z}"}`, 404, "no map layer"},
		{"POST", layers, "{", 400, "expected a MapLayer"},
		{"POST", layers, `{"url":"https://tiles.example"}`, 400, "needs a name"},
		{"POST", layers, `{"name":"Local","url":"file:///etc/passwd"}`, 400, "http or https"},
		{"POST", layers, `{"name":"Odd","type":"Paper","url":"https://tiles.example"}`, 400, "type must be"},
		{"GET", layers + "/none", "", 404, ""},
		{"DELETE", layers + "/none", "", 404, "no map layer"},
		{"DELETE", layers + "/two", "", 200, ""},
	})
	var env struct{ Data []MapLayer }
	_, body := doReq(t, http.DefaultClient, "GET", plainURL(s, layers+"/all"), nil, member)
	if err := json.Unmarshal(body, &env); err != nil || len(env.Data) != 1 || env.Data[0].Name != "Topo 2" || env.Data[0].CreateTime == "" {
		t.Errorf("the layers are %s, %v", body, err)
	}
}

func TestMissionMapLayersSayWhatWentWrong(t *testing.T) {
	s := newTestServer(t, nil)
	testMission(t, s, "Search", "public", "Blue")
	headers := adminHeaders(t, s)
	const layers = "/Marti/api/missions/Search/maplayers"
	const layer = `{"uid":"grid","name":"Grid","url":"https://tiles.example/{z}"}`
	runCalls(t, s, headers, []apiCall{
		{"GET", layers, "", 200, `"data":[]`},
		{"POST", layers, "{", 400, "expected a MapLayer"},
		{"POST", layers, `{"name":""}`, 400, "needs a name"},
		{"PUT", layers, layer, 404, "in the mission"},
		{"POST", layers, layer, 200, `"uid":"grid"`},
		{"PUT", layers, strings.Replace(layer, "Grid", "Grid 2", 1), 200, "Grid 2"},
		{"GET", layers, "", 200, "Grid 2"},
		{"DELETE", layers + "/none", "", 404, "in the mission"},
	})
	breakStorage(t, s)
	runCalls(t, s, headers, []apiCall{
		{"POST", layers, layer, 500, "could not save the map layer"},
		{"DELETE", layers + "/grid", "", 500, "could not save the map layer"},
	})
}
