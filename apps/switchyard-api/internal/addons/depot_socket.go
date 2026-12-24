package addons

import (
	"errors"
	"slices"

	corev1 "k8s.io/api/core/v1"
)

func mountsDepotSocket(mounts []corev1.VolumeMount) bool {
	return slices.ContainsFunc(mounts, func(m corev1.VolumeMount) bool { return m.Name == depotSocketVolume })
}

func otherContainerMountsDepotSocket(pod *corev1.PodSpec) bool {
	for _, c := range pod.Containers {
		if c.Name != "depot-identity" && c.Name != "depot-member-postgrest" && mountsDepotSocket(c.VolumeMounts) {
			return true
		}
	}
	for _, c := range pod.InitContainers {
		if mountsDepotSocket(c.VolumeMounts) {
			return true
		}
	}
	for _, c := range pod.EphemeralContainers {
		if mountsDepotSocket(c.VolumeMounts) {
			return true
		}
	}
	return false
}

func reconcileSocketVolumes(pod *corev1.PodSpec, desired []corev1.Volume, install bool) ([]corev1.Volume, error) {
	owned := slices.ContainsFunc(pod.Containers, func(c corev1.Container) bool {
		return c.Name == "depot-member-postgrest" && mountsDepotSocket(c.VolumeMounts)
	})
	other := otherContainerMountsDepotSocket(pod)
	if install && other {
		return nil, errors.New("another container references the Depot socket volume")
	}
	volumes := slices.Clone(desired)
	for _, v := range pod.Volumes {
		if v.Name == depotSocketVolume {
			if install && !owned {
				return nil, errors.New("an existing volume uses the reserved Depot socket name")
			}
			if owned && !other {
				continue
			}
		}
		volumes = append(volumes, v)
	}
	return volumes, nil
}
