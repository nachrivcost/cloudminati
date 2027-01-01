-- +goose Up
-- attr: searches drive from attribute_values in resource id order.
CREATE INDEX attribute_values_res_bool ON attribute_values (definition_id, value_bool, resource_id)
    WHERE resource_id IS NOT NULL AND value_bool IS NOT NULL;
CREATE INDEX attribute_values_res_text ON attribute_values (definition_id, lower(value_text), resource_id)
    WHERE resource_id IS NOT NULL AND value_text IS NOT NULL;
CREATE INDEX attribute_values_res_number ON attribute_values (definition_id, value_number, resource_id)
    WHERE resource_id IS NOT NULL AND value_number IS NOT NULL;
CREATE INDEX attribute_values_res_date ON attribute_values (definition_id, value_date, resource_id)
    WHERE resource_id IS NOT NULL AND value_date IS NOT NULL;
CREATE INDEX attribute_values_res_any ON attribute_values (definition_id, resource_id) WHERE resource_id IS NOT NULL;
CREATE INDEX attribute_values_options ON attribute_values USING gin (value_options) WHERE value_options IS NOT NULL;

-- +goose Down
DROP INDEX attribute_values_options;
DROP INDEX attribute_values_res_any;
DROP INDEX attribute_values_res_date;
DROP INDEX attribute_values_res_number;
DROP INDEX attribute_values_res_text;
DROP INDEX attribute_values_res_bool;
