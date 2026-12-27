package server

import (
	"strconv"
	"strings"
)

// mapSource is a map from the internet that ATAK lists with its imagery.
type mapSource struct {
	Name        string
	URL         string
	ServerParts string
	TileType    string
	MaxZoom     int
}

const (
	googleTiles       = "https://mt{$serverpart}.google.com/vt/x={$x}&y={$y}&z={$z}&lyrs="
	googleServerParts = "0 1 2 3"
	googleMaxZoom     = 20
	esriTilePath      = "/MapServer/tile/{$z}/{$y}/{$x}"
	esriMaxZoom       = 19
)

// deviceMapSources are the maps a device gets together with its connection.
var deviceMapSources = []mapSource{
	{Name: "Google Satellite", URL: googleTiles + "s", ServerParts: googleServerParts, TileType: "jpg", MaxZoom: googleMaxZoom},
	{Name: "Google Hybrid", URL: googleTiles + "y", ServerParts: googleServerParts, TileType: "jpg", MaxZoom: googleMaxZoom},
	{Name: "Google Streets", URL: googleTiles + "m", ServerParts: googleServerParts, TileType: "png", MaxZoom: googleMaxZoom},
	{Name: "Google Terrain", URL: googleTiles + "p", ServerParts: googleServerParts, TileType: "jpg", MaxZoom: googleMaxZoom},
	{Name: "Esri Satellite", URL: "https://services.arcgisonline.com/ArcGIS/rest/services/World_Imagery" + esriTilePath, TileType: "jpg", MaxZoom: esriMaxZoom},
	{Name: "Esri Firefly", URL: "https://fly.maptiles.arcgis.com/arcgis/rest/services/World_Imagery_Firefly" + esriTilePath, TileType: "jpg", MaxZoom: esriMaxZoom},
}

// xml describes the map in the format of Mobile Atlas Creator, which ATAK and WinTAK read.
func (m mapSource) xml() string {
	var b strings.Builder
	add := func(tag, value string) {
		b.WriteString("  <" + tag + ">" + xmlEscapeASCII(value) + "</" + tag + ">\n")
	}
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<customMapSource>\n")
	add("name", m.Name)
	add("minZoom", "0")
	add("maxZoom", strconv.Itoa(m.MaxZoom))
	add("tileType", m.TileType)
	add("tileUpdate", "None")
	add("url", m.URL)
	if m.ServerParts != "" {
		add("serverParts", m.ServerParts)
	}
	add("backgroundColor", "#000000")
	b.WriteString("</customMapSource>\n")
	return b.String()
}

// mapSourceEntries lists the map files for a package, or nothing when the server is set to send none.
func (s *Server) mapSourceEntries() []zipEntry {
	if !s.Config().MapSources {
		return nil
	}
	entries := make([]zipEntry, 0, len(deviceMapSources))
	for _, m := range deviceMapSources {
		entries = append(entries, zipEntry{Name: "maps/" + strings.ReplaceAll(m.Name, " ", "-") + ".xml", Data: []byte(m.xml())})
	}
	return entries
}
