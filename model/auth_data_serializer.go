package model

import (
	"context"
	"fmt"
	"reflect"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm/schema"
)

type authDataSerializer struct{}

func init() { schema.RegisterSerializer("authsealed", authDataSerializer{}) }

func authDataFieldDomain(field *schema.Field) string {
	// Explicit domains survive table prefixes and embedded read DTOs.
	return field.TagSettings["AUTHDOMAIN"]
}

func (authDataSerializer) Scan(ctx context.Context, field *schema.Field, dst reflect.Value, dbValue any) error {
	if authDataFieldDomain(field) == "" {
		return fmt.Errorf("authentication data field has no storage domain")
	}
	var stored string
	switch value := dbValue.(type) {
	case nil:
	case string:
		stored = value
	case []byte:
		stored = string(value)
	default:
		return fmt.Errorf("invalid stored authentication data type %T", dbValue)
	}
	plaintext, err := common.OpenAuthData(authDataFieldDomain(field), stored)
	if err != nil {
		return err
	}
	return field.Set(ctx, dst, plaintext)
}

func (authDataSerializer) Value(_ context.Context, field *schema.Field, _ reflect.Value, value any) (any, error) {
	if authDataFieldDomain(field) == "" {
		return nil, fmt.Errorf("authentication data field has no storage domain")
	}
	plaintext, ok := value.(string)
	if !ok {
		return nil, fmt.Errorf("invalid authentication data field type %T", value)
	}
	return common.SealAuthData(authDataFieldDomain(field), plaintext)
}
