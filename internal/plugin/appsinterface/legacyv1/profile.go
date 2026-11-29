package legacyv1

import "github.com/z-chenhao/assistant/internal/plugin/appsinterface/contract"

func Account(i int) contract.Account {
	status := i / 16
	public := i&8 != 0
	confirmed := i&4 != 0
	outside := i&2 != 0
	link := i&1 != 0
	p := contract.Account{Visible: !outside && !(status == 4 && confirmed), StatusLabel: "Disconnected", Warning: status == 4 && !confirmed, Pending: status == 2, AuthorizationLink: status == 2 && link, Actions: []string{}}
	if public {
		if status == 1 {
			p.StatusLabel = "Enabled public service"
		}
	} else {
		switch status {
		case 1:
			p.StatusLabel = "Connected"
		case 2:
			p.StatusLabel = "Awaiting authorization"
		case 3:
			p.StatusLabel = "Authorization expired"
		}
	}
	if status != 4 {
		if status != 1 && !public {
			p.Actions = append(p.Actions, "reconnect")
		}
		p.Actions = append(p.Actions, "check", "disconnect")
	}
	return p
}
func Card(i int) contract.Card {
	suggested := i&1 != 0
	noAuth := i&2 != 0
	active := i&4 != 0
	public := i&8 != 0
	managed := i&16 != 0
	alias := i&32 != 0
	label := "Connect"
	if noAuth {
		label = "Enable app"
	}
	return contract.Card{Unavailable: suggested, FirstLabel: label, FirstHidden: active || alias, Additional: !suggested, AdditionalHidden: (!active && !alias) || public, EmptyHidden: managed, ManageHidden: !managed, AddHidden: managed}
}
