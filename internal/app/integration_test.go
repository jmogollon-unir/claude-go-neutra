package app

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestEndToEnd recorre los cinco módulos con una organización creada desde cero:
// cada paso usa lo que produjo el anterior.
func TestEndToEnd(t *testing.T) {
	a, srv := newServer(t)
	root := login(t, srv, "admin@ticketflow.example", "Demo-Admin-2026")

	type identified struct {
		ID int64 `json:"id"`
	}
	id := func(r response) string { return strconv.FormatInt(decode[identified](t, r).ID, 10) }
	post := func(path, token, body string, status int) response {
		t.Helper()
		r := call(t, srv, "POST", path, token, body)
		expect(t, r, status, "")
		return r
	}

	// Módulos 1 y 2: organización nueva y alta de sus miembros por invitación.
	orgID := id(post("/api/v1/organizations", root, `{"name":"Initech"}`, http.StatusCreated))
	org := "/api/v1/organizations/" + orgID
	join := func(inviter, email, role string) (token, userID string) {
		t.Helper()
		post(org+"/invitations", inviter, `{"email":"`+email+`","role":"`+role+`"}`, http.StatusCreated)
		accept, _ := json.Marshal(map[string]string{
			"token": lastInvitation(t, a), "name": email, "password": "clave-segura-1"})
		userID = id(post("/api/v1/invitations/accept", "", string(accept), http.StatusCreated))
		return login(t, srv, email, "clave-segura-1"), userID
	}
	admin, _ := join(root, "jefe@initech.example", "org_admin")
	agent, agentID := join(admin, "agente@initech.example", "agent")

	// Un cliente que se registró por su cuenta se incorpora después.
	post("/api/v1/auth/register", "",
		`{"email":"cliente@initech.example","name":"C","password":"clave-segura-1"}`, http.StatusCreated)
	client, _ := join(admin, "cliente@initech.example", "client")

	// Módulo 3: el cliente abre un ticket y el personal lo atiende.
	ticketID := id(post("/api/v1/tickets", client,
		`{"title":"Servidor caído","description":"No arranca","category":"infra","priority":"urgent"}`, http.StatusCreated))
	ticket := "/api/v1/tickets/" + ticketID
	expect(t, call(t, srv, "PUT", ticket+"/assignee", admin, `{"assignee_id":`+agentID+`}`), http.StatusOK, "agente@initech")
	expect(t, call(t, srv, "PUT", ticket+"/status", agent, `{"status":"closed"}`), http.StatusOK, `"closed_at":"`)

	// Módulo 5: cada parte recibe los avisos que le tocan.
	expect(t, call(t, srv, "GET", "/api/v1/notifications", agent, ""), http.StatusOK, "Ticket #"+ticketID+" asignado")
	expect(t, call(t, srv, "GET", "/api/v1/notifications", client, ""), http.StatusOK, "Cerrado")

	// Módulo 4: exportaciones e informe reflejan los cambios, sin salir de la organización.
	r := call(t, srv, "GET", ticketExport+"?format=csv", agent, "")
	rows := records(t, r.body)
	if len(rows) != 2 || rows[1][1] != "Initech" || rows[1][2] != "Servidor caído" || rows[1][5] != "Cerrado" {
		t.Fatalf("CSV: %q", rows)
	}
	month := time.Now().UTC().Format("2006-01")
	expect(t, call(t, srv, "GET", monthlyReport+"?month="+month, admin, ""), http.StatusOK,
		`"total_opened":1,"total_closed":1`)

	// La auditoría de la organización cuenta la historia completa y solo la suya.
	audit := call(t, srv, "GET", "/api/v1/audit?per_page=100", admin, "")
	for _, action := range []string{"user.invite", "user.invitation_accepted", "auth.login", "ticket.create",
		"ticket.assign", "ticket.status_change", "export.tickets"} {
		expect(t, audit, http.StatusOK, `"action":"`+action+`"`)
	}
	if strings.Contains(audit.body, "acme.example") || strings.Contains(audit.body, "globex.example") {
		t.Fatal("la auditoría muestra otras organizaciones")
	}
	expect(t, call(t, srv, "GET", "/api/v1/audit?action=organization.create", root, ""), http.StatusOK, "Initech")

	// Desactivar al agente corta su acceso; su ticket cerrado conserva el historial.
	post(org+"/users/"+agentID+"/deactivate", admin, "", http.StatusOK)
	expect(t, call(t, srv, "GET", ticket, agent, ""), http.StatusUnauthorized, "unauthenticated")
	expect(t, call(t, srv, "GET", ticket, admin, ""), http.StatusOK, "agente@initech")

	// Desactivar la organización cierra todos los accesos y deja los datos en lectura.
	post(org+"/deactivate", root, "", http.StatusOK)
	for _, token := range []string{admin, client} {
		expect(t, call(t, srv, "GET", ticket, token, ""), http.StatusUnauthorized, "unauthenticated")
	}
	expect(t, call(t, srv, "GET", ticket, root, ""), http.StatusOK, "Servidor caído")
	expect(t, call(t, srv, "PATCH", ticket, root, `{"title":"x"}`), http.StatusConflict, "organization_inactive")
}
