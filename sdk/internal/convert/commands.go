package convert

import (
	"maps"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// CommandMenuItem represents one root command and its descriptions by locale.
type CommandMenuItem struct {
	Name         string
	Descriptions map[string]string
}

// CommandMenuFromProto copies the Core menu snapshot and each locale map for the adapter.
func CommandMenuFromProto(commands []*pb.CommandMenuItem) []CommandMenuItem {
	menu := make([]CommandMenuItem, len(commands))
	for i, command := range commands {
		menu[i] = CommandMenuItem{Name: command.GetName(), Descriptions: maps.Clone(command.GetDescriptions())}
	}
	return menu
}
