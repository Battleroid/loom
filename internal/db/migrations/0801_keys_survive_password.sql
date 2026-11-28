-- API keys outlive a password change (Casey's call): a new password no longer
-- ends them, so a userscript keeps working. Disabling an account still revokes
-- every key (api_keys_revoke_on_disable), and a user revokes their own keys in
-- Settings › API keys.
DROP TRIGGER IF EXISTS api_keys_revoke_on_password;
