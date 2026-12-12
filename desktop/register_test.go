package main

import "testing"

func TestRegistrationDecision(t *testing.T) {
	yes, no := true, false
	const ours = `C:\cp\Swarm.exe`
	cases := []struct {
		cur   string
		saved *bool
		want  regAction
	}{
		{"", nil, regRegister},                                                        // nobody handles it
		{`"C:\cp\Swarm.exe" "%1"`, nil, regNothing},                                   // already ours
		{`"c:\CP\swarm.exe" "%1"`, nil, regNothing},                                   // Windows paths ignore case
		{`"C:\AceStream\ace_player.exe" "%1"`, nil, regAsk},                           // someone else: ask
		{`"C:\AceStream\ace_player.exe" "%1"`, &yes, regRegister},                     // said yes, Ace Stream took it back
		{`"C:\AceStream\ace_player.exe" "%1"`, &no, regNothing},                       // said no: never ask again
		{`"D:\old\Swarm.exe" "%1"`, nil, regRegister},                                 // our app, moved: follow it
		{`"D:\old\CanalPeer.exe" "%1"`, nil, regAsk},                                  // CanalPeer is another app: ask
		{`"C:\Users\x\Downloads\Swarm-1.0.0-windows-x64.exe" "%1"`, nil, regRegister}, // an older download of ours
		{`"C:\Users\x\Downloads\Swarm-1.0.0-windows-x64.exe" "%1"`, &no, regRegister}, // a no was to another app
		{`"C:\Users\x\Downloads\Swarm-1.0.0-windows-x64 (1).exe" "%1"`, nil, regRegister},
		{`"C:\x\SwarmPlayer.exe" "%1"`, nil, regAsk},
	}
	for _, c := range cases {
		if got := registrationDecision(c.cur, ours, c.saved); got != c.want {
			t.Errorf("%q saved=%v: got %v want %v", c.cur, c.saved, got, c.want)
		}
	}
}
