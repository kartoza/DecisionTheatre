// SPDX-FileCopyrightText: 2026 Kartoza
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"os"
	"path/filepath"
	"testing"
)

func writeLookupFixture(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("writing %s: %v", name, err)
	}
}

// Reported: editing a species' count (e.g. "Buffalo") left herbs_tot_kgkm2
// and the functional-group/diet "density" aggregates unchanged, because the
// GeoPackage's short column-name species ("Buffalo") didn't match
// herb_traits_ready.csv's full Common_name ("Cape Buffalo"), so the species
// was silently excluded from every aggregate that depends on trait lookup.
func TestAliasHerbTraitsFromMetadataBridgesShortGeoPackageNames(t *testing.T) {
	dir := t.TempDir()
	writeLookupFixture(t, dir, "herb_traits_ready.csv",
		"Common_name,Body_mass,Diet,HFT_BII,Prop_Grass,DMI_kg_indiv_yr,CH4_kg_indiv_yr\n"+
			"Cape Buffalo,600,Obligate grazer,Megaherbivores,1,3000,80\n"+
			"Impala,49.1,Browser-grazer intermediate,Mixed social,0.5,702,12.5\n")
	writeLookupFixture(t, dir, "metadata.csv",
		"ColumnName,Grouping variable,x_axis\n"+
			"herbs_sp_counts_Buffalo,Species,Cape Buffalo\n"+
			"herbs_sp_kgkm2_Buffalo,Species,Cape Buffalo\n"+
			"herbs_sp_counts_Impala,Species,Impala\n")

	lt := LoadLookupTables(dir)

	if _, ok := lt.herbTraits["Buffalo"]; !ok {
		t.Fatal("expected \"Buffalo\" to be aliased to the \"Cape Buffalo\" trait entry, but it is absent")
	}
	if lt.herbTraits["Buffalo"].BodyMass != 600 {
		t.Errorf("Buffalo alias BodyMass = %v, want 600 (Cape Buffalo's trait)", lt.herbTraits["Buffalo"].BodyMass)
	}
	// Impala's short name already matches its Common_name exactly, so it
	// needs no alias - confirming the fix doesn't disturb the common case.
	if lt.herbTraits["Impala"].BodyMass != 49.1 {
		t.Errorf("Impala BodyMass = %v, want 49.1", lt.herbTraits["Impala"].BodyMass)
	}
}

// Confirms the fix actually closes the loop: a species only reachable by its
// short GeoPackage name now participates in the herd-wide aggregates that
// workflow2aSpeciesCounts recomputes after a count edit.
func TestWorkflow2aSpeciesCountsIncludesAliasedSpecies(t *testing.T) {
	dir := t.TempDir()
	writeLookupFixture(t, dir, "herb_traits_ready.csv",
		"Common_name,Body_mass,Diet,HFT_BII,Prop_Grass,DMI_kg_indiv_yr,CH4_kg_indiv_yr\n"+
			"Cape Buffalo,600,Obligate grazer,Megaherbivores,1,3000,80\n")
	writeLookupFixture(t, dir, "metadata.csv",
		"ColumnName,Grouping variable,x_axis\n"+
			"herbs_sp_counts_Buffalo,Species,Cape Buffalo\n"+
			"herbs_sp_kgkm2_Buffalo,Species,Cape Buffalo\n")

	lt := LoadLookupTables(dir)

	ideal := map[string]float64{
		"herbs_sp_counts_Buffalo": 2.0,
		"herbs_sp_kgkm2_Buffalo":  600, // stale, pre-edit value
	}
	oldIdeal := map[string]float64{
		"herbs_sp_counts_Buffalo": 1.0,
		"herbs_sp_kgkm2_Buffalo":  600,
	}
	changed := map[string]bool{"herbs_sp_counts_Buffalo": true}

	workflow2aSpeciesCounts(ideal, changed, oldIdeal, &LookupData{HerbTraits: lt.herbTraits})

	if got, want := ideal["herbs_sp_kgkm2_Buffalo"], 1200.0; got != want {
		t.Errorf("herbs_sp_kgkm2_Buffalo = %v, want %v (2 indiv * 600kg)", got, want)
	}
	if got, want := ideal[colHerbsTot], 1200.0; got != want {
		t.Errorf("herbs_tot_kgkm2 = %v, want %v - Buffalo was excluded from the total", got, want)
	}
	if got, want := ideal["herbs_fg_counts_Megaherbivores"], 2.0; got != want {
		t.Errorf("herbs_fg_counts_Megaherbivores (density) = %v, want %v - Buffalo was excluded from its functional-group aggregate", got, want)
	}
}

// Reported: editing Cattle/Sheep counts moved herbs_tot_kgkm2 but left
// herbs_tot_minEle_kgkm2 ("Herbivore biomass") frozen at its extraction-time
// value, because nothing in the cascade recomputed it at all.
func TestRecomputeHerbTotalsExcludesMegaherbivoresFromMinEle(t *testing.T) {
	traits := map[string]HerbTrait{
		"Cattle":   {BodyMass: 275, Diet: "Obligate grazer", HFTBII: "Domestic", PropGrass: 1},
		"Elephant": {BodyMass: 3000, Diet: "Browser", HFTBII: hftMegaherbivores, PropGrass: 0.2},
	}

	ideal := map[string]float64{
		"herbs_sp_kgkm2_Cattle":    550, // 2 head
		"herbs_sp_counts_Cattle":   2,
		"herbs_sp_kgkm2_Elephant":  3000, // 1 head
		"herbs_sp_counts_Elephant": 1,
	}

	recomputeHerbTotals(ideal, traits)

	if got, want := ideal[colHerbsTot], 3550.0; got != want {
		t.Fatalf("herbs_tot_kgkm2 = %v, want %v", got, want)
	}
	if got, want := ideal[colHerbsTotMinEle], 550.0; got != want {
		t.Errorf("herbs_tot_minEle_kgkm2 = %v, want %v (total minus the %d kg/km2 Megaherbivores group)", got, want, 3000)
	}

	// Doubling Cattle (a non-megaherbivore) should move minEle by exactly the
	// same amount as the total - the megaherbivore contribution is unchanged.
	ideal["herbs_sp_kgkm2_Cattle"] = 1100
	ideal["herbs_sp_counts_Cattle"] = 4
	recomputeHerbTotals(ideal, traits)
	if got, want := ideal[colHerbsTotMinEle], 1100.0; got != want {
		t.Errorf("after doubling Cattle: herbs_tot_minEle_kgkm2 = %v, want %v", got, want)
	}
}
