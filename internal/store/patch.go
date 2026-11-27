package store

// patch overwrites *dst with *in when the caller sent the field. A nil in
// leaves the stored value alone, which is how partial updates work.
func patch[T any](dst *T, in *T) {
	if in != nil {
		*dst = *in
	}
}

// patchNormalized is patch for a field that must pass through its normalizer
// first. On error *dst is left unchanged and the error is returned as is.
func patchNormalized[T any](dst *T, in *T, normalize func(T) (T, error)) error {
	if in == nil {
		return nil
	}
	v, err := normalize(*in)
	if err != nil {
		return err
	}
	*dst = v
	return nil
}
