package admin

// REDCap fields in an ODM document (Design/ODM_Interchange_Design.md §6.4,
// REQ-ODM-067). REDCap's ODM export states each field's REDCap definition in its
// own namespace — redcap:FieldType, redcap:TextValidationType, redcap:SectionHeader,
// redcap:MatrixGroupName, redcap:BranchingLogic, … — which is the data dictionary
// row the field came from, spelt as attributes. So a REDCap item is converted by
// the dictionary import's own row converter (import_redcap.go, REQ-API-152): a
// REDCap field becomes the same CLARA field whichever of REDCap's exports carried
// it. What the ODM spelling adds is translated here first: the export's names for
// three types and two validations, the choices taken from the CodeList, a
// checkbox spread over one item per box, and the label in Question.

import (
	"database/sql"
	"fmt"
	"strings"

	"csms/api/internal/db"
	"csms/api/internal/validate"
)

// redcapODMTypes are the field types REDCap's ODM export spells differently from
// its data dictionary; every other name is the same in both.
var redcapODMTypes = map[string]string{
	"select":   "dropdown",
	"textarea": "notes",
}

// redcapODMValidations are the validation names REDCap's ODM export spells
// differently from its data dictionary.
var redcapODMValidations = map[string]string{
	"int":   "integer",
	"float": "number",
}

// odmNoteCodes maps the dictionary converter's warning codes onto the ODM
// report's vocabulary (§7).
var odmNoteCodes = map[string]string{
	"converted":         "type_mapped",
	"dropped_attribute": "attribute_ignored",
	"skipped":           "element_ignored",
}

// isREDCapItem reports whether an item carries REDCap's field definition and no
// CLARA extension (a CLARA document is read the CLARA way, §5).
func isREDCapItem(item *odmItemDef) bool {
	return item.ext == nil && item.choiceExt == nil && strings.TrimSpace(item.redcap["FieldType"]) != ""
}

// odmREDCapField converts one REDCap item into the field it defines and the
// column its values live in. keep is false for an item that imports as no field
// (a file upload, as in the dictionary import); its record values are then
// passed over. A checkbox arrives as one item per box: each returns the same
// parent field — built once by the caller — and its own box column. warned names
// the fields whose conversion notes are already on the report, so a checkbox's
// notes appear once rather than once per box.
func odmREDCapField(mdv *odmMetaDataVersion, item *odmItemDef, registry map[string]bool,
	firstEvent string, warned map[string]bool, problems *odmProblems) (db.Field, *odmColumn, bool) {

	rc := item.redcap
	kind := strings.ToLower(strings.TrimSpace(rc["FieldType"]))
	box := kind == "checkbox"
	source := item.name
	if box {
		// The parent's name: REDCap's variable, which the box name extends with ___<code>.
		if source = strings.TrimSpace(rc["Variable"]); source == "" {
			source, _, _ = db.SplitCheckboxSub(item.name)
		}
	}
	fieldName, renamed := odmSanitizeName(source, "field", 0)
	if renamed && !warned[fieldName] {
		problems.add("", "", "name_renamed", fmt.Sprintf("the item %q is imported as %q", source, fieldName))
	}

	dictType := kind
	if t, ok := redcapODMTypes[kind]; ok {
		dictType = t
	}
	validation := strings.TrimSpace(rc["TextValidationType"])
	if v, ok := redcapODMValidations[validation]; ok {
		validation = v
	}
	cols := map[string]string{
		"type":       dictType,
		"label":      item.question, // REDCap's label; CLARA's own files put it in Description
		"section":    rc["SectionHeader"],
		"note":       rc["FieldNote"],
		"branching":  rc["BranchingLogic"],
		"annotation": rc["FieldAnnotation"],
		"required":   rc["RequiredField"],
		"identifier": rc["Identifier"],
		"validation": validation,
		"matrix":     rc["MatrixGroupName"],
		"alignment":  rc["CustomAlignment"],
		"min":        item.min,
		"max":        item.max,
	}
	cl := mdv.codeLists[item.codelistOID]
	switch kind {
	case "checkbox":
		if cl != nil {
			cols["choices"] = cl.redcap["CheckboxChoices"] // the whole list, as the dictionary spells it
		}
	case "calc":
		cols["choices"] = rc["Calculation"]
	}

	rd := &importReader{registry: registry}
	rf, kept := rd.convertRow("", 0, fieldName, cols)
	if !warned[fieldName] {
		for _, n := range rd.warnings {
			code := odmNoteCodes[n.Code]
			if code == "" {
				code = "attribute_ignored"
			}
			problems.add("", fieldName, code, n.Message)
		}
	}
	if !kept && len(rd.problems) == 0 {
		warned[fieldName] = true
		return db.Field{}, nil, false // skipped with its reason (a file field)
	}
	f := rf.field
	if !kept {
		// A type the dictionary import refuses outright: ODM still carries the item's
		// values, so it is kept as free text and named (§3.4's type_mapped).
		if !warned[fieldName] {
			problems.add("", fieldName, "type_mapped", fmt.Sprintf(
				"REDCap's %q field %q has no counterpart here and is imported as a text field", kind, fieldName))
		}
		f = db.Field{FieldName: fieldName, FieldType: "text", FieldLabel: textOf(item.question),
			FieldNote: textOf(rc["FieldNote"]), SectionHeader: textOf(rc["SectionHeader"])}
	}
	warned[fieldName] = true

	switch f.FieldType {
	case "dropdown", "radio", "matrix":
		// The coded choices travel in the CodeList, as ODM spells them (§3.5).
		if !f.Choices.Valid && cl != nil {
			if grammar := odmChoiceGrammar(cl); grammar != "" {
				f.Choices = sql.NullString{String: grammar, Valid: true}
			}
		}
	case "calculated":
		expr := validate.QualifyRefs(rf.calcSource, firstEvent)
		f.Calculation = sql.NullString{String: expr, Valid: expr != ""}
	}
	fixTypeAttrs(&f)

	if f.FieldType == "description" {
		return f, nil, true // display text: no column, REDCap's data never carries it
	}
	column := &odmColumn{name: f.FieldName, field: f}
	if box && f.FieldType == "checkbox" {
		column.choiceColumn = true
		column.name = item.name // the box's column, <field>___<code>
		column.choiceLabel = item.question
	}
	return f, column, true
}
