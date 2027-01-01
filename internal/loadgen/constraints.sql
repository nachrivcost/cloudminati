-- Applied after the bulk load: validating in one pass is much faster than row by row.
ALTER TABLE clients ADD UNIQUE (name);
ALTER TABLE projects ADD FOREIGN KEY (client_id) REFERENCES clients, ADD UNIQUE (client_id, name);
ALTER TABLE cloud_accounts ADD FOREIGN KEY (project_id) REFERENCES projects, ADD UNIQUE (provider, external_id);
ALTER TABLE resources ADD FOREIGN KEY (account_id) REFERENCES cloud_accounts, ADD FOREIGN KEY (normalized_type) REFERENCES normalized_types;
ALTER TABLE resource_ips ADD FOREIGN KEY (resource_id) REFERENCES resources;
ALTER TABLE resource_fqdns ADD FOREIGN KEY (resource_id) REFERENCES resources;
ALTER TABLE images ADD UNIQUE (digest);
ALTER TABLE software_packages ADD UNIQUE (ecosystem, name);
ALTER TABLE inventories ADD FOREIGN KEY (host_resource_id) REFERENCES resources, ADD FOREIGN KEY (image_id) REFERENCES images;
ALTER TABLE inventory_items ADD FOREIGN KEY (inventory_id) REFERENCES inventories, ADD FOREIGN KEY (package_id) REFERENCES software_packages;
