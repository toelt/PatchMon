ALTER TABLE patch_policies ADD COLUMN IF NOT EXISTS reboot_after_patch BOOLEAN NOT NULL DEFAULT false;
