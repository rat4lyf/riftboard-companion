package main

// Optional local controls reproduce v1.4.15's explicit, honest fallback for
// extra items Riot's live inventory omits. Only this PC can access the UI.
// Never send override controls or credentials to the public backend.
import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const questControlAddress = "127.0.0.1:18765"

type LocalQuestControls struct {
	mu       sync.Mutex
	matchKey string
	values   map[string]int
}

func newLocalQuestControls() *LocalQuestControls {
	return &LocalQuestControls{values: map[string]int{}}
}
func (c *LocalQuestControls) resetMatch(h QuestPurchaseHistory) {
	key := fmt.Sprintf("%s|%.0f|%s", h.Roster, h.StartEstimate, h.GameID)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.matchKey != key {
		c.values = map[string]int{}
		c.matchKey = key
	}
}
func (c *LocalQuestControls) set(key string, value *int) bool {
	if key != "BLUE:BOTTOM" && key != "RED:BOTTOM" && key != "BLUE:UTILITY" && key != "RED:UTILITY" {
		return false
	}
	if value != nil {
		if strings.HasSuffix(key, "UTILITY") {
			if *value < 0 || *value > 2 {
				return false
			}
		} else if *value != 0 && !questBootIDs[*value] {
			return false
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if value == nil {
		delete(c.values, key)
	} else {
		c.values[key] = *value
	}
	return true
}
func (c *LocalQuestControls) valuesCopy() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := map[string]int{}
	for k, v := range c.values {
		m[k] = v
	}
	return m
}
func (c *LocalQuestControls) Decorate(game map[string]any) {
	vals := c.valuesCopy()
	for _, raw := range list(game["allPlayers"]) {
		p := object(raw)
		key := questRoleKey(p)
		count, ok := vals[key]
		if !ok {
			continue
		}
		orig := list(p["items"])
		items := make([]any, 0, len(orig)+1)
		for _, entry := range orig {
			it := object(entry)
			if strings.HasSuffix(key, ":UTILITY") && nn(it["itemID"]) == 2055 {
				continue
			}
			if strings.HasSuffix(key, ":BOTTOM") && (isQuestBoot(it) || nn(it["itemID"]) == 1207) {
				continue
			}
			items = append(items, entry)
		}
		if count > 0 {
			label := "Control Ward"
			id := 2055
			if strings.HasSuffix(key, ":BOTTOM") {
				id = count
				label = "Boots #" + strconv.Itoa(id)
			}
			items = append(items, map[string]any{"itemID": float64(id), "displayName": label, "count": float64(1), "slot": float64(7)})
			if strings.HasSuffix(key, ":UTILITY") {
				object(items[len(items)-1])["count"] = float64(count)
			}
		}
		p["items"] = items
	}
}
func questControlsHandler(controls *LocalQuestControls) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		_, _ = w.Write([]byte(questControlPage))
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" {
			_ = json.NewEncoder(w).Encode(map[string]any{"overrides": controls.valuesCopy()})
			return
		}
		if r.Method != "POST" {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if o := r.Header.Get("Origin"); o != "http://"+questControlAddress {
			http.Error(w, "Forbidden origin", 403)
			return
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			http.Error(w, "JSON required", 415)
			return
		}
		var input struct {
			Key   string `json:"key"`
			Value *int   `json:"value"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF || !controls.set(input.Key, input.Value) {
			http.Error(w, "Invalid override", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "overrides": controls.valuesCopy()})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		// Bind and validate the authority: loopback binding alone does not stop
		// a browser visiting a hostile hostname that resolves to 127.0.0.1.
		if r.Host != questControlAddress {
			http.Error(w, "Forbidden host", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+questControlAddress {
			http.Error(w, "Forbidden origin", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
func startQuestControls(controls *LocalQuestControls) (*http.Server, error) {
	ln, e := net.Listen("tcp", questControlAddress)
	if e != nil {
		return nil, e
	}
	server := &http.Server{Handler: questControlsHandler(controls), ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8 * 1024}
	go func() { _ = server.Serve(ln) }()
	return server, nil
}
func stopQuestControls(srv *http.Server) {
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

const questControlPage = `<!doctype html><html><head><meta charset="utf-8"><title>Riftboard • Local Quest Controls</title>
<style>body{margin:0;background:#111122;color:#f5f3ff;font:16px system-ui,sans-serif;padding:35px;max-width:720px}h1{font-size:26px;color:#d9c6ff}p{color:#c4b8d8;line-height:1.5}.line{margin:16px 0;padding:16px;background:#24233c;border-radius:9px}label{display:block;margin-bottom:9px;font-weight:600}select{width:100%;padding:10px;background:#171626;color:#fff;border:1px solid #6c5c91;border-radius:7px;font-size:15px}#status{color:#b9ebc1;margin-top:18px;font-size:14px}</style></head><body><h1>Riftboard • Quest item corrections</h1><p>For your local Windows companion only. <b>Auto</b> displays Riot-reported values. Choose a verified item/count only if the game API hides the real quest slot. Overrides reset on the next match. Results are published through your existing authenticated companion.</p><div id="rows"></div><div id="status">Controls active only while the Riftboard companion worker is running.</div>
<script>const sides=['BLUE','RED'];const roles=['BOTTOM','UTILITY'];const boots=[[0,'No boots'],[1001,'Boots'],[3006,'Berserker\'s Greaves'],[3009,'Boots of Swiftness'],[3010,'Synchronized Souls'],[3020,'Sorcerer\'s Shoes'],[3047,'Plated Steelcaps'],[3111,'Mercury\'s Treads'],[3117,'Mobility Boots'],[3158,'Ionian Boots of Lucidity'],[3170,'Upgraded boots (3170)'],[3171,'Upgraded boots (3171)'],[3172,'Upgraded boots (3172)'],[3173,'Upgraded boots (3173)'],[3174,'Upgraded boots (3174)'],[3175,'Upgraded boots (3175)'],[3176,'Upgraded boots (3176)'],[3177,'Upgraded boots (3177)'],[3178,'Upgraded boots (3178)']];const opts=(role)=>[['','Auto (use Riot data)'],...(role==='UTILITY'?[[0,'Confirmed empty'],[1,'1 Control Ward'],[2,'2 Control Wards']]:boots)];const rows=document.getElementById('rows');async function save(key,val){try{const r=await fetch('/api',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({key,value:val===''?null:Number(val)})});if(!r.ok)throw Error('HTTP '+r.status);document.getElementById('status').textContent=key+' updated';}catch(e){document.getElementById('status').textContent='Save failed: '+e.message}}async function init(){let current={};try{const r=await fetch('/api');current=(await r.json()).overrides||{}}catch{}for(const side of sides)for(const role of roles){const key=side+':'+role;const div=document.createElement('div');div.className='line';const label=document.createElement('label');label.textContent=side+' '+(role==='BOTTOM'?'ADC boots':'Support Control Wards');const select=document.createElement('select');for(const [value,name] of opts(role)){const o=document.createElement('option');o.value=String(value);o.textContent=name;select.appendChild(o)}select.value=Object.hasOwn(current,key)?String(current[key]):'';select.onchange=()=>save(key,select.value);div.append(label,select);rows.appendChild(div)}}init();</script></body></html>`
