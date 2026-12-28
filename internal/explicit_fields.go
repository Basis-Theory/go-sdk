package internal

import (
	"math/big"
	"reflect"
	"strings"
)

// HandleExplicitFields processes a struct to remove `omitempty` from
// fields that have been explicitly set (as indicated by their corresponding bit in explicitFields).
// Note that `marshaler` should be an embedded struct to avoid infinite recursion.
// Returns an interface{} that can be passed to json.Marshal.
func HandleExplicitFields(marshaler interface{}, explicitFields *big.Int) interface{} {
	val := reflect.ValueOf(marshaler)
	typ := reflect.TypeOf(marshaler)

	// Handle pointer types
	if val.Kind() == reflect.Ptr {
		if val.IsNil() {
			return nil
		}
		val = val.Elem()
		typ = typ.Elem()
	}

	// Only handle struct types
	if val.Kind() != reflect.Struct {
		return marshaler
	}

	// Handle embedded struct pattern
	var sourceVal reflect.Value
	var sourceType reflect.Type

	// Fields declared beside the embedded struct, such as dates in the API's format. Like encoding/json, they win
	// over the embedded field of the same name.
	siblings := make(map[string]int)

	// Check if this is an embedded struct pattern
	if typ.NumField() > 0 && typ.Field(0).Anonymous {
		// This is likely an embedded struct, get the embedded value
		embeddedField := val.Field(0)
		sourceVal = embeddedField
		sourceType = embeddedField.Type()
		for i := 1; i < typ.NumField(); i++ {
			siblings[typ.Field(i).Name] = i
		}
	} else {
		// Regular struct
		sourceVal = val
		sourceType = typ
	}

	// If no explicit fields set, use standard marshaling
	if explicitFields == nil || explicitFields.Sign() == 0 {
		return marshaler
	}

	// Create a new struct type with modified tags
	fields := make([]reflect.StructField, 0, sourceType.NumField()+len(siblings))
	values := make([]reflect.Value, 0, cap(fields))

	for i := 0; i < sourceType.NumField(); i++ {
		field := sourceType.Field(i)

		// Skip unexported fields and the explicitFields field itself
		if !field.IsExported() || field.Name == "explicitFields" {
			continue
		}

		value := sourceVal.Field(i)
		if sibling, ok := siblings[field.Name]; ok {
			field = typ.Field(sibling)
			value = val.Field(sibling)
		}

		// Check if this field has been explicitly set
		fieldBit := big.NewInt(1)
		fieldBit.Lsh(fieldBit, uint(i))
		if big.NewInt(0).And(explicitFields, fieldBit).Sign() != 0 {
			// Remove omitempty from the json tag
			tag := field.Tag.Get("json")
			if tag != "" && tag != "-" {
				// Parse the json tag, remove omitempty from options
				parts := strings.Split(tag, ",")
				if len(parts) > 1 {
					var newParts []string
					newParts = append(newParts, parts[0]) // Keep the field name
					for _, part := range parts[1:] {
						if strings.TrimSpace(part) != "omitempty" {
							newParts = append(newParts, part)
						}
					}
					tag = strings.Join(newParts, ",")
				}

				// Reconstruct the struct tag
				newTag := `json:"` + tag + `"`
				if urlTag := field.Tag.Get("url"); urlTag != "" {
					newTag += ` url:"` + urlTag + `"`
				}

				field.Tag = reflect.StructTag(newTag)
			}
		}

		fields = append(fields, field)
		values = append(values, value)
	}

	for i := 1; i <= len(siblings); i++ {
		if _, replaced := sourceType.FieldByName(typ.Field(i).Name); !replaced {
			fields = append(fields, typ.Field(i))
			values = append(values, val.Field(i))
		}
	}

	// Create new struct type with modified tags
	newType := reflect.StructOf(fields)
	newVal := reflect.New(newType).Elem()

	for i, value := range values {
		newVal.Field(i).Set(value)
	}

	return newVal.Interface()
}
