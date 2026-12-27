// aos-desktop: load autoconfig.cfg from the application directory.
// Firefox reads all *.js files in defaults/pref/ at startup.
// general.config.obscure_value=0 means autoconfig.cfg is plain JS (not XOR-obfuscated).
pref("general.config.filename", "autoconfig.cfg");
pref("general.config.obscure_value", 0);
