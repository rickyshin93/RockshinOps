//go:build !darwin

package metrics

func CollectSensors() Sensors {
	return emptySensors()
}

func CollectSensorsSummary() Sensors {
	return emptySensors()
}
