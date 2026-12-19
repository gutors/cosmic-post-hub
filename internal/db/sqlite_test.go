package db

import "testing"

func TestOpenAndSeedDefaultPresets(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("erro ao abrir SQLite em memória: %v", err)
	}
	defer database.Close()

	presets, err := database.ListPresets()
	if err != nil {
		t.Fatalf("erro ao listar presets: %v", err)
	}
	if len(presets) != 4 {
		t.Fatalf("esperados 4 presets padrão, obtidos %d", len(presets))
	}

	maragogi, err := database.GetPresetBySlug("maragogi")
	if err != nil {
		t.Fatalf("preset maragogi não encontrado: %v", err)
	}
	if len(maragogi.IGCollaborators) != 1 || maragogi.IGCollaborators[0] != "tudosobremaragogi" {
		t.Fatalf("collab maragogi inesperado: %+v", maragogi.IGCollaborators)
	}
}
