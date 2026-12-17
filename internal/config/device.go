package config

import "github.com/mydevmachine/devmachine/internal/device"

// DeviceSelf says which machine this computer is, as its device file says.
// Nil means the file does not say, and `self: true` in the configuration
// stands. It is a variable so tests decide what the device says.
var DeviceSelf = func() (*string, error) {
	dir, err := device.Dir()
	if err != nil {
		return nil, err
	}
	s, err := device.Load(dir)
	if err != nil {
		return nil, err
	}
	return s.Self, nil
}

// applyDeviceSelf makes the device file, when it names a machine or none,
// the one word on which machine is this computer. The configuration is shared
// by every device of the network, so its own `self: true` is only a fallback
// for a device that never said.
func (c *Config) applyDeviceSelf(self *string) {
	if self == nil {
		return
	}
	for i := range c.Machines {
		m := &c.Machines[i]
		declared := m.Self
		m.Self = m.Name == *self
		m.SelfByDevice = m.Self
		m.OtherDevice = declared && !m.Self
	}
}
