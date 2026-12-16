package cli

import "golang.org/x/sys/windows/registry"

func registerBrowserManifest(path string) error {
	for _, prefix := range []string{`Software\Google\Chrome\NativeMessagingHosts\`, `Software\Microsoft\Edge\NativeMessagingHosts\`} {
		key, _, err := registry.CreateKey(registry.CURRENT_USER, prefix+browserHost, registry.SET_VALUE)
		if err != nil {
			return err
		}
		err = key.SetStringValue("", path)
		key.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
